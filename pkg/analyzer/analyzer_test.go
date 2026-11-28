package analyzer_test

import (
	"strings"
	"testing"

	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/demo"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/kube"
)

func TestDemoClusterDetectsAllCPUAndGPUAnomalies(t *testing.T) {
	snap := demo.Snapshot()
	rep := analyzer.Analyze(snap, analyzer.Options{Mode: "all", ThrottleThreshold: 5.0})

	if rep.Summary.TotalNodes != 4 {
		t.Fatalf("expected 4 nodes, got %d", rep.Summary.TotalNodes)
	}
	if rep.Summary.GPUNodes != 2 {
		t.Fatalf("expected 2 GPU nodes, got %d", rep.Summary.GPUNodes)
	}

	expectedCodes := []string{
		"CPU_NUMA_UNALIGNED",
		"CPU_HOUSEKEEPING_MISSING",
		"CPU_PINNING_NOT_GUARANTEED",
		"CPU_PINNING_FRACTIONAL_MILLICORES",
		"CFS_CPU_THROTTLING",
		"GPU_HARDWARE_XID_FAULT",
		"GPU_POD_PENDING",
		"GPU_NVML_VERSION_MISMATCH",
		"GPU_NO_SHARING_CONFIGURED",
	}

	foundCodes := map[string]bool{}
	for _, f := range rep.Findings {
		foundCodes[f.Code] = true
	}

	for _, want := range expectedCodes {
		if !foundCodes[want] {
			t.Errorf("expected diagnostic code %q to be detected, got findings: %+v", want, rep.Findings)
		}
	}
}

func TestGPUFragmentationDeadlockDetection(t *testing.T) {
	snap := analyzer.ClusterSnapshot{
		ContextName: "frag-test",
		Nodes: []kube.Node{
			makeGPUNode("gpu-01", "4", "2"),
			makeGPUNode("gpu-02", "4", "2"),
		},
		Pods: []kube.Pod{
			makeGPUPod("running-a", "gpu-01", "Running", "2"),
			makeGPUPod("running-b", "gpu-02", "Running", "2"),
			makeGPUPod("pending-distributed", "", "Pending", "4"),
		},
	}

	rep := analyzer.Analyze(snap, analyzer.Options{Mode: "gpu"})
	foundFrag := false
	for _, f := range rep.Findings {
		if f.Code == "GPU_POD_PENDING" && strings.Contains(f.Message, "Fragmentation Deadlock") {
			foundFrag = true
		}
	}
	if !foundFrag {
		t.Fatalf("expected GPU Fragmentation Deadlock finding, got: %+v", rep.Findings)
	}
}

func makeGPUNode(name, alloc, used string) kube.Node {
	_ = used
	var n kube.Node
	n.Metadata.Name = name
	n.Status.Capacity = map[string]string{"nvidia.com/gpu": alloc, "cpu": "32"}
	n.Status.Allocatable = map[string]string{"nvidia.com/gpu": alloc, "cpu": "32"}
	return n
}

func makeGPUPod(name, node, phase, gpus string) kube.Pod {
	return kube.Pod{
		Metadata: kube.ObjectMeta{Name: name, Namespace: "ai"},
		Spec: kube.PodSpec{
			NodeName: node,
			Containers: []kube.Container{
				{Name: "worker", Resources: kube.ResourceRequirements{Limits: map[string]string{"nvidia.com/gpu": gpus}}},
			},
		},
		Status: kube.PodStatus{Phase: phase},
	}
}
