package kube

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Client is a lightweight, zero-bloat Kubernetes REST client supporting kubeconfig,
// client certs, bearer tokens, exec credential plugins (EKS/GKE/AKS/OIDC), and in-cluster auth.
type Client struct {
	Server      string
	ContextName string
	HTTPClient  *http.Client
	BearerToken string
}

type kubeConfig struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server                   string `yaml:"server"`
			CertificateAuthority     string `yaml:"certificate-authority"`
			CertificateAuthorityData string `yaml:"certificate-authority-data"`
			InsecureSkipTLSVerify    bool   `yaml:"insecure-skip-tls-verify"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster string `yaml:"cluster"`
			User    string `yaml:"user"`
		} `yaml:"context"`
	} `yaml:"contexts"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Token                 string `yaml:"token"`
			TokenFile             string `yaml:"tokenFile"`
			ClientCertificate     string `yaml:"client-certificate"`
			ClientCertificateData string `yaml:"client-certificate-data"`
			ClientKey             string `yaml:"client-key"`
			ClientKeyData         string `yaml:"client-key-data"`
			Exec                  *struct {
				Command string   `yaml:"command"`
				Args    []string `yaml:"args"`
				Env     []struct {
					Name  string `yaml:"name"`
					Value string `yaml:"value"`
				} `yaml:"env"`
			} `yaml:"exec"`
		} `yaml:"user"`
	} `yaml:"users"`
}

type execCredential struct {
	Status struct {
		Token               string `json:"token"`
		ClientCertificate   string `json:"clientCertificateData"`
		ClientKey           string `json:"clientKeyData"`
	} `json:"status"`
}

// NewClient builds a Kubernetes REST client from kubeconfig or in-cluster service account.
func NewClient(kubeconfigPath, contextOverride string) (*Client, error) {
	if kubeconfigPath == "" {
		if env := os.Getenv("KUBECONFIG"); env != "" {
			parts := filepath.SplitList(env)
			if len(parts) > 0 {
				kubeconfigPath = parts[0]
			}
		} else if home, err := os.UserHomeDir(); err == nil {
			kubeconfigPath = filepath.Join(home, ".kube", "config")
		}
	}

	raw, err := os.ReadFile(kubeconfigPath)
	if err != nil {
		// Fallback to in-cluster config
		return newInClusterClient()
	}

	var cfg kubeConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse kubeconfig: %w", err)
	}

	ctxName := cfg.CurrentContext
	if contextOverride != "" {
		ctxName = contextOverride
	}

	var clusterName, userName string
	for _, c := range cfg.Contexts {
		if c.Name == ctxName {
			clusterName = c.Context.Cluster
			userName = c.Context.User
			break
		}
	}
	if clusterName == "" {
		return nil, fmt.Errorf("context %q not found in %s", ctxName, kubeconfigPath)
	}

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	var serverURL string
	baseDir := filepath.Dir(kubeconfigPath)

	for _, cl := range cfg.Clusters {
		if cl.Name == clusterName {
			serverURL = strings.TrimRight(cl.Cluster.Server, "/")
			tlsCfg.InsecureSkipVerify = cl.Cluster.InsecureSkipTLSVerify
			if !cl.Cluster.InsecureSkipTLSVerify {
				var caPEM []byte
				if cl.Cluster.CertificateAuthorityData != "" {
					caPEM, _ = base64.StdEncoding.DecodeString(cl.Cluster.CertificateAuthorityData)
				} else if cl.Cluster.CertificateAuthority != "" {
					p := cl.Cluster.CertificateAuthority
					if !filepath.IsAbs(p) {
						p = filepath.Join(baseDir, p)
					}
					caPEM, _ = os.ReadFile(p)
				}
				if len(caPEM) > 0 {
					pool := x509.NewCertPool()
					pool.AppendCertsFromPEM(caPEM)
					tlsCfg.RootCAs = pool
				}
			}
			break
		}
	}

	var token string
	for _, u := range cfg.Users {
		if u.Name != userName {
			continue
		}
		token = u.User.Token
		if token == "" && u.User.TokenFile != "" {
			b, _ := os.ReadFile(u.User.TokenFile)
			token = strings.TrimSpace(string(b))
		}

		var certPEM, keyPEM []byte
		if u.User.ClientCertificateData != "" {
			certPEM, _ = base64.StdEncoding.DecodeString(u.User.ClientCertificateData)
		} else if u.User.ClientCertificate != "" {
			p := u.User.ClientCertificate
			if !filepath.IsAbs(p) {
				p = filepath.Join(baseDir, p)
			}
			certPEM, _ = os.ReadFile(p)
		}
		if u.User.ClientKeyData != "" {
			keyPEM, _ = base64.StdEncoding.DecodeString(u.User.ClientKeyData)
		} else if u.User.ClientKey != "" {
			p := u.User.ClientKey
			if !filepath.IsAbs(p) {
				p = filepath.Join(baseDir, p)
			}
			keyPEM, _ = os.ReadFile(p)
		}

		if u.User.Exec != nil {
			cmd := exec.Command(u.User.Exec.Command, u.User.Exec.Args...)
			cmd.Env = os.Environ()
			for _, e := range u.User.Exec.Env {
				cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
			}
			out, err := cmd.Output()
			if err != nil {
				return nil, fmt.Errorf("exec credential plugin %s failed: %w", u.User.Exec.Command, err)
			}
			var ec execCredential
			if err := json.Unmarshal(out, &ec); err == nil {
				if ec.Status.Token != "" {
					token = ec.Status.Token
				}
				if ec.Status.ClientCertificate != "" && ec.Status.ClientKey != "" {
					certPEM = []byte(ec.Status.ClientCertificate)
					keyPEM = []byte(ec.Status.ClientKey)
				}
			}
		}

		if len(certPEM) > 0 && len(keyPEM) > 0 {
			if pair, err := tls.X509KeyPair(certPEM, keyPEM); err == nil {
				tlsCfg.Certificates = []tls.Certificate{pair}
			}
		}
		break
	}

	return &Client{
		Server:      serverURL,
		ContextName: ctxName,
		BearerToken: token,
		HTTPClient: &http.Client{
			Timeout:   12 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsCfg},
		},
	}, nil
}

func newInClusterClient() (*Client, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, fmt.Errorf("no kubeconfig found and not running inside a Kubernetes cluster (pass --demo to preview)")
	}
	tokenBytes, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/token")
	if err != nil {
		return nil, err
	}
	caBytes, _ := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/ca.crt")
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caBytes)
	return &Client{
		Server:      fmt.Sprintf("https://%s:%s", host, port),
		ContextName: "in-cluster",
		BearerToken: strings.TrimSpace(string(tokenBytes)),
		HTTPClient: &http.Client{
			Timeout:   12 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		},
	}, nil
}

func (c *Client) GetRaw(apiPath string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, c.Server+apiPath, nil)
	if err != nil {
		return nil, err
	}
	if c.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d on %s: %s", resp.StatusCode, apiPath, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func (c *Client) GetJSON(apiPath string, target any) error {
	b, err := c.GetRaw(apiPath)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}
