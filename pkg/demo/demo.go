package demo

import (
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/kube"
)

// Snapshot returns a realistic multi-node Bare-Metal HFT + NVIDIA H100/L40S cluster snapshot
// so engineers can preview `kubectl hw-doctor --demo` without an active kubeconfig.
func Snapshot() analyzer.ClusterSnapshot {
	perfClass := "performance-low-latency"
	return analyzer.ClusterSnapshot{
		ContextName: "prod-eu-baremetal-01 (DEMO)",
		Nodes: []kube.Node{
			{
				Metadata: kube.ObjectMeta{
					Name:   "bm-hft-epyc-01",
					Labels: map[string]string{"kubernetes.io/arch": "amd64"},
				},
				Status: struct {
					Capacity    map[string]string    `json:"capacity"`
					Allocatable map[string]string    `json:"allocatable"`
					Conditions  []kube.NodeCondition `json:"conditions"`
				}{
					Capacity:    map[string]string{"cpu": "32", "hugepages-1Gi": "64Gi"},
					Allocatable: map[string]string{"cpu": "28", "hugepages-1Gi": "64Gi"},
				},
			},
			{
				Metadata: kube.ObjectMeta{
					Name:   "bm-hft-epyc-02",
					Labels: map[string]string{"kubernetes.io/arch": "amd64"},
				},
				Status: struct {
					Capacity    map[string]string    `json:"capacity"`
					Allocatable map[string]string    `json:"allocatable"`
					Conditions  []kube.NodeCondition `json:"conditions"`
				}{
					Capacity:    map[string]string{"cpu": "32", "hugepages-1Gi": "64Gi"},
					Allocatable: map[string]string{"cpu": "32", "hugepages-1Gi": "64Gi"},
				},
			},
			{
				Metadata: kube.ObjectMeta{
					Name: "gpu-h100-node-01",
					Labels: map[string]string{
						"nvidia.com/gpu.product":  "NVIDIA-H100-80GB-HBM3",
						"nvidia.com/mig.strategy": "none",
					},
				},
				Spec: struct {
					Taints []kube.Taint `json:"taints"`
				}{
					Taints: []kube.Taint{{Key: "nvidia.com/gpu", Value: "present", Effect: "NoSchedule"}},
				},
				Status: struct {
					Capacity    map[string]string    `json:"capacity"`
					Allocatable map[string]string    `json:"allocatable"`
					Conditions  []kube.NodeCondition `json:"conditions"`
				}{
					Capacity:    map[string]string{"cpu": "96", "nvidia.com/gpu": "4"},
					Allocatable: map[string]string{"cpu": "94", "nvidia.com/gpu": "4"},
				},
			},
			{
				Metadata: kube.ObjectMeta{
					Name: "gpu-l40s-node-02",
					Labels: map[string]string{
						"nvidia.com/gpu.product":  "NVIDIA-L40S",
						"nvidia.com/gpu.replicas": "4",
					},
				},
				Spec: struct {
					Taints []kube.Taint `json:"taints"`
				}{
					Taints: []kube.Taint{{Key: "nvidia.com/gpu", Value: "present", Effect: "NoSchedule"}},
				},
				Status: struct {
					Capacity    map[string]string    `json:"capacity"`
					Allocatable map[string]string    `json:"allocatable"`
					Conditions  []kube.NodeCondition `json:"conditions"`
				}{
					Capacity:    map[string]string{"cpu": "64", "nvidia.com/gpu": "8"},
					Allocatable: map[string]string{"cpu": "62", "nvidia.com/gpu": "8"},
					Conditions: []kube.NodeCondition{
						{
							Type:    "GPUProblem",
							Status:  "True",
							Reason:  "XidError",
							Message: "NVRM: Xid (PCI:0000:41:00): 79, pid=18492, GPU has fallen off the bus",
						},
					},
				},
			},
		},
		NodeConfigz: map[string]*kube.KubeletConfigz{
			"bm-hft-epyc-01": {
				KubeletConfig: struct {
					CPUManagerPolicy        string            `json:"cpuManagerPolicy"`
					CPUManagerPolicyOptions map[string]string `json:"cpuManagerPolicyOptions"`
					TopologyManagerPolicy   string            `json:"topologyManagerPolicy"`
					TopologyManagerScope    string            `json:"topologyManagerScope"`
					MemoryManagerPolicy     string            `json:"memoryManagerPolicy"`
					ReservedSystemCPUs      string            `json:"reservedSystemCPUs"`
				}{
					CPUManagerPolicy:        "static",
					CPUManagerPolicyOptions: map[string]string{"full-pcpus-only": "true"},
					TopologyManagerPolicy:   "single-numa-node",
					MemoryManagerPolicy:     "Static",
					ReservedSystemCPUs:      "0-3",
				},
			},
			"bm-hft-epyc-02": {
				KubeletConfig: struct {
					CPUManagerPolicy        string            `json:"cpuManagerPolicy"`
					CPUManagerPolicyOptions map[string]string `json:"cpuManagerPolicyOptions"`
					TopologyManagerPolicy   string            `json:"topologyManagerPolicy"`
					TopologyManagerScope    string            `json:"topologyManagerScope"`
					MemoryManagerPolicy     string            `json:"memoryManagerPolicy"`
					ReservedSystemCPUs      string            `json:"reservedSystemCPUs"`
				}{
					CPUManagerPolicy:      "static",
					TopologyManagerPolicy: "none",
					ReservedSystemCPUs:    "",
				},
			},
		},
		NodeMetrics: map[string]string{
			"bm-hft-epyc-02": `
container_cpu_cfs_periods_total{container="order-router",namespace="trading",pod="fix-gateway-7d8f9"} 1200
container_cpu_cfs_throttled_periods_total{container="order-router",namespace="trading",pod="fix-gateway-7d8f9"} 438
`,
		},
		Pods: []kube.Pod{
			{
				Metadata: kube.ObjectMeta{
					Name:        "fx-matching-engine-bad",
					Namespace:   "trading",
					Annotations: map[string]string{"irq-load-balancing.crio.io": "disable"},
				},
				Spec: kube.PodSpec{
					NodeName:         "bm-hft-epyc-01",
					RuntimeClassName: &perfClass,
					Containers: []kube.Container{
						{
							Name: "engine",
							Resources: kube.ResourceRequirements{
								Requests: map[string]string{"cpu": "2500m", "memory": "4Gi", "hugepages-1Gi": "4Gi"},
								Limits:   map[string]string{"cpu": "3500m", "memory": "8Gi", "hugepages-1Gi": "4Gi"},
							},
						},
					},
				},
				Status: kube.PodStatus{
					Phase:    "Running",
					QOSClass: "Burstable",
				},
			},
			{
				Metadata: kube.ObjectMeta{Name: "rag-embedder-small", Namespace: "ai-prod"},
				Spec: kube.PodSpec{
					NodeName:    "gpu-h100-node-01",
					Tolerations: []kube.Toleration{{Key: "nvidia.com/gpu", Operator: "Exists", Effect: "NoSchedule"}},
					Containers: []kube.Container{
						{
							Name: "embedder",
							Resources: kube.ResourceRequirements{
								Limits: map[string]string{"nvidia.com/gpu": "2"},
							},
						},
					},
				},
				Status: kube.PodStatus{Phase: "Running", QOSClass: "Burstable"},
			},
			{
				Metadata: kube.ObjectMeta{Name: "vllm-llama3-70b", Namespace: "ai-prod"},
				Spec: kube.PodSpec{
					Containers: []kube.Container{
						{
							Name: "vllm",
							Resources: kube.ResourceRequirements{
								Limits: map[string]string{"nvidia.com/gpu": "4"},
							},
						},
					},
				},
				Status: kube.PodStatus{Phase: "Pending", QOSClass: "Guaranteed"},
			},
			{
				Metadata: kube.ObjectMeta{Name: "triton-vision-worker", Namespace: "ai-prod"},
				Spec: kube.PodSpec{
					NodeName:    "gpu-l40s-node-02",
					Tolerations: []kube.Toleration{{Key: "nvidia.com/gpu", Operator: "Exists", Effect: "NoSchedule"}},
					Containers: []kube.Container{
						{
							Name: "triton",
							Resources: kube.ResourceRequirements{
								Limits: map[string]string{"nvidia.com/gpu": "2"},
							},
						},
					},
				},
				Status: kube.PodStatus{
					Phase: "Running",
					ContainerStatuses: []kube.ContainerStatus{
						{
							Name:         "triton",
							RestartCount: 7,
							LastState: kube.ContainerState{
								Terminated: &kube.StateReason{
									Reason:   "Error",
									ExitCode: 1,
									Message:  "RuntimeError: Failed to initialize NVML: Driver/library version mismatch",
								},
							},
						},
					},
				},
			},
		},
	}
}
