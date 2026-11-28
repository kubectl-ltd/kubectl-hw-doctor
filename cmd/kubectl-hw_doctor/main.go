package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/demo"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/kube"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/render"
)

var Version = "0.1.0"

func main() {
	var (
		kubeconfig        string
		kubecontext       string
		namespace         string
		allNamespaces     bool
		outputFormat      string
		throttleThreshold float64
		noColor           bool
		runDemo           bool
	)

	fs := flag.NewFlagSet("kubectl-hw-doctor", flag.ExitOnError)
	fs.StringVar(&kubeconfig, "kubeconfig", "", "Path to kubeconfig file (defaults to $KUBECONFIG or ~/.kube/config)")
	fs.StringVar(&kubecontext, "context", "", "Kubernetes context override")
	fs.StringVar(&namespace, "n", "", "Inspect a specific namespace (default: all namespaces)")
	fs.StringVar(&namespace, "namespace", "", "Inspect a specific namespace (default: all namespaces)")
	fs.BoolVar(&allNamespaces, "A", true, "Inspect workloads across all namespaces")
	fs.BoolVar(&allNamespaces, "all-namespaces", true, "Inspect workloads across all namespaces")
	fs.StringVar(&outputFormat, "o", "table", "Output format: table | json | markdown")
	fs.StringVar(&outputFormat, "output", "table", "Output format: table | json | markdown")
	fs.Float64Var(&throttleThreshold, "throttle-threshold", 5.0, "Minimum CFS CPU throttling percentage to flag")
	fs.BoolVar(&noColor, "no-color", false, "Disable ANSI color output")
	fs.BoolVar(&runDemo, "demo", false, "Run against built-in sample Bare-Metal HFT + H100/L40S cluster")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `kubectl hw-doctor v%s — Bare-Metal CPU Pinning, NUMA, CFS Throttling & GPU Cluster Doctor
Built by KubeCTL Ltd (https://kubectl.ltd)

Usage:
  kubectl hw-doctor [all|cpu|gpu|version] [flags]

Subcommands:
  all       Run both CPU/NUMA/Throttling and GPU/MIG/NVML/Xid diagnostics (default)
  cpu       Inspect Kubelet Static CPUManager, NUMA alignment, HugePages & live cAdvisor CFS throttling
  gpu       Diagnose Pending GPU pods, NVML mismatches, Xid hardware faults & MIG/Time-Slicing waste
  version   Print version information

Flags:
`, Version)
		fs.PrintDefaults()
	}

	// Support subcommand either before or after flags
	mode := "all"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub := strings.ToLower(args[0])
		switch sub {
		case "all", "cpu", "gpu":
			mode = sub
			args = args[1:]
		case "version":
			fmt.Printf("kubectl-hw-doctor v%s (https://kubectl.ltd)\n", Version)
			return
		case "help":
			fs.Usage()
			return
		}
	}

	_ = fs.Parse(args)
	if os.Getenv("NO_COLOR") != "" {
		noColor = true
	}

	var snap analyzer.ClusterSnapshot
	if runDemo {
		snap = demo.Snapshot()
	} else {
		var err error
		snap, err = collectLiveSnapshot(kubeconfig, kubecontext, namespace, mode)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error connecting to Kubernetes cluster: %v\nTip: Run 'kubectl hw-doctor --demo' to preview sample diagnostics.\n", err)
			os.Exit(1)
		}
	}

	rep := analyzer.Analyze(snap, analyzer.Options{
		Mode:              mode,
		Namespace:         namespace,
		ThrottleThreshold: throttleThreshold,
	})

	if err := render.Write(os.Stdout, rep, outputFormat, noColor); err != nil {
		fmt.Fprintf(os.Stderr, "Error rendering output: %v\n", err)
		os.Exit(1)
	}
}

func collectLiveSnapshot(kubeconfig, kubecontext, namespace, mode string) (analyzer.ClusterSnapshot, error) {
	client, err := kube.NewClient(kubeconfig, kubecontext)
	if err != nil {
		return analyzer.ClusterSnapshot{}, err
	}

	snap := analyzer.ClusterSnapshot{
		ContextName: client.ContextName,
		NodeConfigz: map[string]*kube.KubeletConfigz{},
		NodeMetrics: map[string]string{},
	}

	var nodeList kube.NodeList
	if err := client.GetJSON("/api/v1/nodes", &nodeList); err != nil {
		return snap, fmt.Errorf("list nodes: %w", err)
	}
	snap.Nodes = nodeList.Items

	podPath := "/api/v1/pods"
	evPath := "/api/v1/events"
	if namespace != "" {
		podPath = fmt.Sprintf("/api/v1/namespaces/%s/pods", namespace)
		evPath = fmt.Sprintf("/api/v1/namespaces/%s/events", namespace)
	}

	var podList kube.PodList
	if err := client.GetJSON(podPath, &podList); err != nil {
		return snap, fmt.Errorf("list pods: %w", err)
	}
	snap.Pods = podList.Items

	var evList kube.EventList
	if err := client.GetJSON(evPath, &evList); err == nil {
		snap.Events = evList.Items
	}

	// Query per-node Kubelet /proxy/configz and /proxy/metrics/cadvisor concurrently (best-effort if RBAC restricts nodes/proxy)
	if mode == "all" || mode == "cpu" {
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)

		for _, n := range snap.Nodes {
			nodeName := n.Metadata.Name
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				var cfg kube.KubeletConfigz
				if err := client.GetJSON(fmt.Sprintf("/api/v1/nodes/%s/proxy/configz", nodeName), &cfg); err == nil {
					mu.Lock()
					snap.NodeConfigz[nodeName] = &cfg
					mu.Unlock()
				}

				if raw, err := client.GetRaw(fmt.Sprintf("/api/v1/nodes/%s/proxy/metrics/cadvisor", nodeName)); err == nil {
					mu.Lock()
					snap.NodeMetrics[nodeName] = string(raw)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	return snap, nil
}
