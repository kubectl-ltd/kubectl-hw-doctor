package analyzer

import (
	"bufio"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/kube"
	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/types"
)

const (
	DocURLCPU = "https://kubectl.ltd/kubernetes-cpu-pinning-irq-isolation-low-latency.html"
	DocURLGPU = "https://kubectl.ltd/kubernetes-gpu-sharing-troubleshooting-guide.html"
)

// ClusterSnapshot holds raw Kubernetes objects + optional Kubelet configz & cAdvisor metrics.
type ClusterSnapshot struct {
	ContextName string
	Nodes       []kube.Node
	Pods        []kube.Pod
	Events      []kube.Event
	NodeConfigz map[string]*kube.KubeletConfigz
	NodeMetrics map[string]string // raw Prometheus exposition text from /proxy/metrics/cadvisor
}

type Options struct {
	Mode              string // "all", "cpu", "gpu"
	Namespace         string // "" = all namespaces
	ThrottleThreshold float64
}

var (
	xidRegex    = regexp.MustCompile(`(?i)Xid(?:\s*\([^)]*\))?[:\s]+(\d+)`)
	metricRegex = regexp.MustCompile(`^(container_cpu_cfs_(?:throttled_)?periods_total)\{([^}]*)\}\s+([0-9.eE+-]+)`)
	labelRegex  = regexp.MustCompile(`([a-zA-Z0-9_]+)="([^"]*)"`)
)

// Analyze runs the CPU/NUMA/Throttling and GPU/MIG/NVML/Xid diagnostic engines.
func Analyze(snap ClusterSnapshot, opts Options) types.Report {
	if opts.Mode == "" {
		opts.Mode = "all"
	}
	if opts.ThrottleThreshold <= 0 {
		opts.ThrottleThreshold = 5.0
	}

	runCPU := opts.Mode == "all" || opts.Mode == "cpu"
	runGPU := opts.Mode == "all" || opts.Mode == "gpu"

	report := types.Report{
		ClusterContext: snap.ContextName,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
		Mode:           opts.Mode,
	}

	// Calculate allocated GPUs & HugePages per node from active (Running/Pending bound) pods
	gpuAllocByNode := map[string]int64{}
	hp1GiUsedByNode := map[string]int64{}
	for _, pod := range snap.Pods {
		if pod.Spec.NodeName == "" || pod.Status.Phase == "Succeeded" || pod.Status.Phase == "Failed" {
			continue
		}
		for _, c := range pod.Spec.Containers {
			gpuAllocByNode[pod.Spec.NodeName] += countContainerGPUs(c)
			if v, ok := c.Resources.Requests["hugepages-1Gi"]; ok && v != "" && v != "0" {
				hp1GiUsedByNode[pod.Spec.NodeName]++
			}
		}
	}

	nodeMap := map[string]types.NodeSummary{}
	rawNodeMap := map[string]kube.Node{}

	for _, n := range snap.Nodes {
		rawNodeMap[n.Metadata.Name] = n
		ns := types.NodeSummary{
			Name:                  n.Metadata.Name,
			CPUCapacity:           n.Status.Capacity["cpu"],
			CPUAllocatable:        n.Status.Allocatable["cpu"],
			CPUManagerPolicy:      "unknown",
			TopologyManagerPolicy: "unknown",
			HugePages1GiCap:       nonZero(n.Status.Capacity["hugepages-1Gi"]),
			HugePages2MiCap:       nonZero(n.Status.Capacity["hugepages-2Mi"]),
			Labels:                n.Metadata.Labels,
		}

		for _, t := range n.Spec.Taints {
			ns.Taints = append(ns.Taints, fmt.Sprintf("%s=%s:%s", t.Key, t.Value, t.Effect))
		}

		if cfg, ok := snap.NodeConfigz[n.Metadata.Name]; ok && cfg != nil {
			kc := cfg.KubeletConfig
			if kc.CPUManagerPolicy != "" {
				ns.CPUManagerPolicy = kc.CPUManagerPolicy
			} else {
				ns.CPUManagerPolicy = "none"
			}
			if kc.TopologyManagerPolicy != "" {
				ns.TopologyManagerPolicy = kc.TopologyManagerPolicy
			} else {
				ns.TopologyManagerPolicy = "none"
			}
			ns.MemoryManagerPolicy = kc.MemoryManagerPolicy
			ns.ReservedSystemCPUs = kc.ReservedSystemCPUs
			if v, ok := kc.CPUManagerPolicyOptions["full-pcpus-only"]; ok {
				ns.FullPCPUsOnly = v
			}
		} else if lbl, ok := n.Metadata.Labels["cpumanager"]; ok && lbl == "true" {
			ns.CPUManagerPolicy = "static"
		}

		// GPU capacity & sharing mode detection
		ns.GPUCapacity = countNodeGPUs(n.Status.Capacity)
		ns.GPUAllocatable = countNodeGPUs(n.Status.Allocatable)
		ns.GPUAllocated = gpuAllocByNode[n.Metadata.Name]
		ns.GPUModel = detectGPUModel(n.Metadata.Labels)
		ns.GPUSharingMode = detectGPUSharingMode(n)

		if ns.CPUManagerPolicy == "static" {
			report.Summary.StaticCPUNodes++
		}
		if ns.GPUCapacity > 0 {
			report.Summary.GPUNodes++
			report.Summary.TotalGPUs += ns.GPUAllocatable
			report.Summary.AllocatedGPUs += ns.GPUAllocated
		}

		report.Nodes = append(report.Nodes, ns)
		nodeMap[ns.Name] = ns
	}
	report.Summary.TotalNodes = len(report.Nodes)

	// =====================================================================
	// ENGINE 1: CPU Pinning, NUMA Alignment, HugePages & Live CFS Throttling
	// =====================================================================
	if runCPU {
		for _, ns := range report.Nodes {
			// Check 1A: Static CPUManager without single-numa-node TopologyManager
			if ns.CPUManagerPolicy == "static" && ns.TopologyManagerPolicy == "none" {
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityWarning,
					Domain:         types.DomainCPU,
					Code:           "CPU_NUMA_UNALIGNED",
					Resource:       "Node/" + ns.Name,
					Message:        "Node enables cpuManagerPolicy=static but topologyManagerPolicy=none (risk of cross-socket UPI/Infinity Fabric latency).",
					Recommendation: "Set topologyManagerPolicy: single-numa-node and full-pcpus-only: \"true\" in KubeletConfiguration.",
					DocURL:         DocURLCPU,
				})
			}
			// Check 1B: Static CPUManager without reservedSystemCPUs
			if ns.CPUManagerPolicy == "static" && ns.ReservedSystemCPUs == "" {
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityWarning,
					Domain:         types.DomainCPU,
					Code:           "CPU_HOUSEKEEPING_MISSING",
					Resource:       "Node/" + ns.Name,
					Message:        "Node uses static CPUManager without explicit reservedSystemCPUs; OS/IRQ/Kubelet daemons may contend with workload cores.",
					Recommendation: "Configure reservedSystemCPUs (e.g. \"0-3\") aligned with kernel isolcpus/irqaffinity.",
					DocURL:         DocURLCPU,
				})
			}
			// Check 1C: Allocated 1Gi HugePages stranded idle on node
			if ns.HugePages1GiCap != "" && hp1GiUsedByNode[ns.Name] == 0 {
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityInfo,
					Domain:         types.DomainCPU,
					Code:           "HUGEPAGES_STRANDED",
					Resource:       "Node/" + ns.Name,
					Message:        fmt.Sprintf("Node reserves %s of 1Gi HugePages in RAM, but 0 active pods consume hugepages-1Gi.", ns.HugePages1GiCap),
					Recommendation: "Mount hugepages-1Gi in target low-latency/KubeVirt pods or reclaim unused HugePages boot parameters.",
					DocURL:         DocURLCPU,
				})
			}
		}

		// Check 1D: Pods attempting low-latency / CPU pinning with broken QoS or fractional CPUs
		for _, pod := range snap.Pods {
			if opts.Namespace != "" && pod.Metadata.Namespace != opts.Namespace {
				continue
			}
			if pod.Status.Phase == "Succeeded" || pod.Status.Phase == "Failed" {
				continue
			}
			podRef := fmt.Sprintf("Pod/%s/%s", pod.Metadata.Namespace, pod.Metadata.Name)
			wantsLowLatency := hasLowLatencyIntent(pod)
			ns, onKnownNode := nodeMap[pod.Spec.NodeName]

			if wantsLowLatency {
				if pod.Status.QOSClass != "Guaranteed" {
					report.Findings = append(report.Findings, types.Finding{
						Severity:       types.SeverityCritical,
						Domain:         types.DomainCPU,
						Code:           "CPU_PINNING_NOT_GUARANTEED",
						Resource:       podRef,
						Message:        fmt.Sprintf("Latency-sensitive pod has QoS=%s instead of Guaranteed; Kubelet forces it onto the shared CFS CPU pool!", pod.Status.QOSClass),
						Recommendation: "Set identical integer CPU and memory requests == limits across every container in the Pod.",
						DocURL:         DocURLCPU,
					})
				}
				for _, c := range pod.Spec.Containers {
					cpuLim := c.Resources.Limits["cpu"]
					if strings.HasSuffix(cpuLim, "m") {
						report.Findings = append(report.Findings, types.Finding{
							Severity:       types.SeverityCritical,
							Domain:         types.DomainCPU,
							Code:           "CPU_PINNING_FRACTIONAL_MILLICORES",
							Resource:       podRef + " (" + c.Name + ")",
							Message:        fmt.Sprintf("Container specifies fractional CPU limit (%s); Kubelet Static CPUManager only pins whole integer CPUs.", cpuLim),
							Recommendation: "Change CPU requests and limits to an exact whole integer (e.g. \"2\", \"4\", \"8\").",
							DocURL:         DocURLCPU,
						})
					}
				}
				if onKnownNode && ns.CPUManagerPolicy == "none" {
					report.Findings = append(report.Findings, types.Finding{
						Severity:       types.SeverityWarning,
						Domain:         types.DomainCPU,
						Code:           "CPU_PINNING_NODE_POLICY_NONE",
						Resource:       podRef,
						Message:        fmt.Sprintf("Scheduled on node %s where cpuManagerPolicy=none; exclusive physical cores are NOT pinned.", ns.Name),
						Recommendation: "Enable cpuManagerPolicy: static on target bare-metal node pool and add nodeSelector.",
						DocURL:         DocURLCPU,
					})
				}
			}
		}

		// Check 1E: Live Kubelet cAdvisor CFS Throttling Parser
		for nodeName, rawMetrics := range snap.NodeMetrics {
			stats := parseCAdvisorThrottling(nodeName, rawMetrics, opts.Namespace, opts.ThrottleThreshold)
			report.Throttled = append(report.Throttled, stats...)
		}
		sort.Slice(report.Throttled, func(i, j int) bool {
			return report.Throttled[i].ThrottledPct > report.Throttled[j].ThrottledPct
		})
		for _, th := range report.Throttled {
			sev := types.SeverityWarning
			if th.ThrottledPct >= 25.0 {
				sev = types.SeverityCritical
			}
			report.Findings = append(report.Findings, types.Finding{
				Severity:       sev,
				Domain:         types.DomainCPU,
				Code:           "CFS_CPU_THROTTLING",
				Resource:       fmt.Sprintf("Pod/%s/%s (%s)", th.Namespace, th.Pod, th.Container),
				Message:        fmt.Sprintf("Container is suffering %.1f%% CFS CPU throttling on node %s (%.0f/%.0f periods throttled).", th.ThrottledPct, th.Node, th.ThrottledPeriods, th.PeriodsTotal),
				Recommendation: "Raise/remove CFS CPU limits for bursty services, or switch latency-critical pods to Guaranteed integer CPUs with cpu-quota disabled.",
				DocURL:         DocURLCPU,
			})
		}
	}

	// =====================================================================
	// ENGINE 2: GPU Pending Root-Cause, NVML/Xid Crash Doctor & MIG/Sharing
	// =====================================================================
	if runGPU {
		// Check 2A: Unshared full datacenter GPUs (underutilization warning)
		for _, ns := range report.Nodes {
			if ns.GPUCapacity > 0 && ns.GPUSharingMode == "None (1 Pod = 1 Whole GPU)" && ns.GPUAllocated > 0 {
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityInfo,
					Domain:         types.DomainGPU,
					Code:           "GPU_NO_SHARING_CONFIGURED",
					Resource:       "Node/" + ns.Name,
					Message:        fmt.Sprintf("Node (%s, %d/%d GPUs allocated) has neither NVIDIA MIG nor Time-Slicing/DRA enabled; lightweight pods lock entire GPUs.", ns.GPUModel, ns.GPUAllocated, ns.GPUAllocatable),
					Recommendation: "Configure NVIDIA MIG (A100/H100/H200) or GPU Operator Time-Slicing / Kubernetes DRA for inference & dev workloads.",
					DocURL:         DocURLGPU,
				})
			}
			// Check GPU node conditions for Xid / NVML / Thermal problems
			if rawNode, ok := rawNodeMap[ns.Name]; ok {
				for _, cond := range rawNode.Status.Conditions {
					msgLower := strings.ToLower(cond.Message + " " + cond.Reason)
					if matches := xidRegex.FindStringSubmatch(cond.Message); len(matches) > 1 {
						report.Findings = append(report.Findings, types.Finding{
							Severity:       types.SeverityCritical,
							Domain:         types.DomainGPU,
							Code:           "GPU_HARDWARE_XID_FAULT",
							Resource:       "Node/" + ns.Name,
							Message:        fmt.Sprintf("Hardware NVIDIA Xid %s detected in node condition (%s): %s", matches[1], cond.Type, cond.Message),
							Recommendation: "Cordon & drain node immediately; inspect PCIe bus seating, PSU rails, or HBM ECC errors via nvidia-bug-report.sh.",
							DocURL:         DocURLGPU,
						})
					} else if strings.Contains(msgLower, "nvml") || strings.Contains(msgLower, "gpuproblem") {
						report.Findings = append(report.Findings, types.Finding{
							Severity:       types.SeverityCritical,
							Domain:         types.DomainGPU,
							Code:           "GPU_NODE_HEALTH_DEGRADED",
							Resource:       "Node/" + ns.Name,
							Message:        fmt.Sprintf("Node condition %s=%s reports GPU issue: %s", cond.Type, cond.Status, cond.Message),
							Recommendation: "Verify NVIDIA GPU Operator daemonsets and driver container match running Linux kernel.",
							DocURL:         DocURLGPU,
						})
					}
				}
			}
		}

		// Check 2B: Pending GPU Pods & CrashLoopBackOff NVML / CUDA OOM inspection
		for _, pod := range snap.Pods {
			if opts.Namespace != "" && pod.Metadata.Namespace != opts.Namespace {
				continue
			}
			podRef := fmt.Sprintf("Pod/%s/%s", pod.Metadata.Namespace, pod.Metadata.Name)
			reqGPUs := int64(0)
			for _, c := range pod.Spec.Containers {
				reqGPUs += countContainerGPUs(c)
			}

			// Diagnose Pending GPU Pods
			if reqGPUs > 0 && pod.Status.Phase == "Pending" {
				reason, rec := diagnosePendingGPUPod(pod, reqGPUs, snap.Nodes, gpuAllocByNode)
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityCritical,
					Domain:         types.DomainGPU,
					Code:           "GPU_POD_PENDING",
					Resource:       podRef,
					Message:        reason,
					Recommendation: rec,
					DocURL:         DocURLGPU,
				})
			}

			// Inspect container statuses for NVML mismatch / CUDA OOM / Xid
			for _, cs := range pod.Status.ContainerStatuses {
				for _, st := range []*kube.StateReason{cs.State.Waiting, cs.State.Terminated, cs.LastState.Terminated} {
					if st == nil {
						continue
					}
					combined := strings.ToLower(st.Reason + " " + st.Message)
					if strings.Contains(combined, "driver/library version mismatch") || strings.Contains(combined, "failed to initialize nvml") {
						report.Findings = append(report.Findings, types.Finding{
							Severity:       types.SeverityCritical,
							Domain:         types.DomainGPU,
							Code:           "GPU_NVML_VERSION_MISMATCH",
							Resource:       podRef + " (" + cs.Name + ")",
							Message:        "Container crashed with 'Failed to initialize NVML: Driver/library version mismatch' (host user-space libs out of sync with nvidia.ko).",
							Recommendation: "Disable unattended NVIDIA apt/yum upgrades on hosts and manage containerized drivers via NVIDIA GPU Operator ClusterPolicy.",
							DocURL:         DocURLGPU,
						})
						break
					}
					if strings.Contains(combined, "cuda out of memory") || strings.Contains(combined, "cublas_status_alloc_failed") {
						report.Findings = append(report.Findings, types.Finding{
							Severity:       types.SeverityWarning,
							Domain:         types.DomainGPU,
							Code:           "GPU_CUDA_OOM",
							Resource:       podRef + " (" + cs.Name + ")",
							Message:        "Container terminated due to CUDA VRAM Out-Of-Memory (often caused by unisolated Time-Slicing or oversized KV-cache).",
							Recommendation: "Switch from Time-Slicing to hardware-isolated NVIDIA MIG slices, cap --gpu-memory-utilization in vLLM, or autoscale with DCGM/KEDA.",
							DocURL:         DocURLGPU,
						})
						break
					}
				}
			}
		}

		// Check 2C: Cluster Events for Xid 79/48/63/74 or FailedScheduling / RuntimeClass nvidia errors
		seenEventKeys := map[string]bool{}
		for _, ev := range snap.Events {
			if opts.Namespace != "" && ev.InvolvedObject.Namespace != "" && ev.InvolvedObject.Namespace != opts.Namespace {
				continue
			}
			msg := ev.Message
			if matches := xidRegex.FindStringSubmatch(msg); len(matches) > 1 {
				key := "xid:" + ev.InvolvedObject.Name + ":" + matches[1]
				if !seenEventKeys[key] {
					seenEventKeys[key] = true
					report.Findings = append(report.Findings, types.Finding{
						Severity:       types.SeverityCritical,
						Domain:         types.DomainGPU,
						Code:           "GPU_EVENT_XID_" + matches[1],
						Resource:       fmt.Sprintf("%s/%s", ev.InvolvedObject.Kind, ev.InvolvedObject.Name),
						Message:        fmt.Sprintf("Fatal NVIDIA Xid %s hardware event: %s", matches[1], msg),
						Recommendation: "Deploy Node Problem Detector + DCGM health checks to auto-taint/cordon degraded GPU nodes on Xid 79/48/63/74.",
						DocURL:         DocURLGPU,
					})
				}
			} else if strings.Contains(strings.ToLower(msg), "runtimeclass \"nvidia\" not found") {
				key := "rc:" + ev.InvolvedObject.Namespace + "/" + ev.InvolvedObject.Name
				if !seenEventKeys[key] {
					seenEventKeys[key] = true
					report.Findings = append(report.Findings, types.Finding{
						Severity:       types.SeverityCritical,
						Domain:         types.DomainGPU,
						Code:           "GPU_RUNTIMECLASS_MISSING",
						Resource:       fmt.Sprintf("Pod/%s/%s", ev.InvolvedObject.Namespace, ev.InvolvedObject.Name),
						Message:        "Pod blocked: RuntimeClass \"nvidia\" does not exist in cluster.",
						Recommendation: "Install NVIDIA GPU Operator / Container Toolkit so the nvidia RuntimeClass and containerd hook are registered.",
						DocURL:         DocURLGPU,
					})
				}
			}
		}
	}

	// Tally findings by severity
	for _, f := range report.Findings {
		switch f.Severity {
		case types.SeverityCritical:
			report.Summary.CriticalCount++
		case types.SeverityWarning:
			report.Summary.WarningCount++
		case types.SeverityInfo:
			report.Summary.InfoCount++
		}
	}

	return report
}

func countNodeGPUs(res map[string]string) int64 {
	var total int64
	for k, v := range res {
		if k == "nvidia.com/gpu" || strings.HasPrefix(k, "nvidia.com/mig-") || k == "amd.com/gpu" {
			n, _ := strconv.ParseInt(v, 10, 64)
			total += n
		}
	}
	return total
}

func countContainerGPUs(c kube.Container) int64 {
	var total int64
	source := c.Resources.Limits
	if len(source) == 0 {
		source = c.Resources.Requests
	}
	for k, v := range source {
		if k == "nvidia.com/gpu" || strings.HasPrefix(k, "nvidia.com/mig-") || k == "amd.com/gpu" {
			n, _ := strconv.ParseInt(v, 10, 64)
			total += n
		}
	}
	return total
}

func detectGPUModel(labels map[string]string) string {
	for _, k := range []string{"nvidia.com/gpu.product", "accelerator", "k8s.amazonaws.com/accelerator", "cloud.google.com/gke-accelerator"} {
		if v := labels[k]; v != "" {
			return v
		}
	}
	return ""
}

func detectGPUSharingMode(n kube.Node) string {
	for k, v := range n.Status.Capacity {
		if strings.HasPrefix(k, "nvidia.com/mig-") && v != "0" {
			return "MIG (" + strings.TrimPrefix(k, "nvidia.com/") + ")"
		}
	}
	if s := n.Metadata.Labels["nvidia.com/mig.strategy"]; s != "" && s != "none" {
		return "MIG (" + s + ")"
	}
	if rep := n.Metadata.Labels["nvidia.com/gpu.replicas"]; rep != "" && rep != "1" {
		return "Time-Slicing (x" + rep + ")"
	}
	if countNodeGPUs(n.Status.Capacity) > 0 {
		return "None (1 Pod = 1 Whole GPU)"
	}
	return "-"
}

func hasLowLatencyIntent(pod kube.Pod) bool {
	if pod.Spec.RuntimeClassName != nil {
		rc := strings.ToLower(*pod.Spec.RuntimeClassName)
		if strings.Contains(rc, "perf") || strings.Contains(rc, "latency") || strings.Contains(rc, "rt") {
			return true
		}
	}
	for k := range pod.Metadata.Annotations {
		kl := strings.ToLower(k)
		if strings.Contains(kl, "irq-load-balancing") || strings.Contains(kl, "cpu-load-balancing") || strings.Contains(kl, "cpu-quota") {
			return true
		}
	}
	for _, c := range pod.Spec.Containers {
		for k, v := range c.Resources.Requests {
			if strings.HasPrefix(k, "hugepages-") && v != "0" {
				return true
			}
			if strings.Contains(k, "sriov") {
				return true
			}
		}
	}
	return false
}

func diagnosePendingGPUPod(pod kube.Pod, reqGPUs int64, nodes []kube.Node, allocByNode map[string]int64) (string, string) {
	var gpuNodes []kube.Node
	var totalFree int64
	var maxFreeOnSingleNode int64

	for _, n := range nodes {
		allocatable := countNodeGPUs(n.Status.Allocatable)
		if allocatable == 0 {
			continue
		}
		gpuNodes = append(gpuNodes, n)
		free := allocatable - allocByNode[n.Metadata.Name]
		if free < 0 {
			free = 0
		}
		totalFree += free
		if free > maxFreeOnSingleNode {
			maxFreeOnSingleNode = free
		}
	}

	if len(gpuNodes) == 0 {
		return fmt.Sprintf("Pod requests %d GPU(s), but cluster has 0 GPU-capable nodes registered.", reqGPUs),
			"Verify NVIDIA GPU Operator / Device Plugin daemonset is running and nodes advertise nvidia.com/gpu."
	}

	// Check taint toleration mismatch first
	untoleratedTaints := 0
	for _, n := range gpuNodes {
		if !podToleratesNode(pod, n) {
			untoleratedTaints++
		}
	}
	if untoleratedTaints == len(gpuNodes) {
		return fmt.Sprintf("Pod requests %d GPU(s), but fails to tolerate taints on all %d GPU node(s) (e.g. nvidia.com/gpu:NoSchedule).", reqGPUs, len(gpuNodes)),
			"Add tolerations for key: \"nvidia.com/gpu\" (operator: Exists, effect: NoSchedule) to Pod spec."
	}

	if totalFree >= reqGPUs && maxFreeOnSingleNode < reqGPUs {
		return fmt.Sprintf("GPU Fragmentation Deadlock: Pod needs %d GPUs on one node; %d GPUs are free cluster-wide, but max free on any single node is %d.", reqGPUs, totalFree, maxFreeOnSingleNode),
			"Deploy CNCF Kueue for gang/cohort scheduling & defragmentation, or split distributed job across single-GPU replicas."
	}

	if totalFree < reqGPUs {
		return fmt.Sprintf("GPU Capacity Exhausted: Pod requests %d GPU(s), but only %d free GPU(s) remain across %d GPU node(s).", reqGPUs, totalFree, len(gpuNodes)),
			"Enable NVIDIA MIG / Time-Slicing for lightweight pods, configure Kueue preemption priorities, or autoscale GPU node pool."
	}

	return fmt.Sprintf("Pod requesting %d GPU(s) is Pending due to nodeSelector/affinity or unbound PVC constraints.", reqGPUs),
		"Inspect pod nodeSelector (e.g. nvidia.com/gpu.product) and PersistentVolumeClaim binding status."
}

func podToleratesNode(pod kube.Pod, node kube.Node) bool {
	for _, t := range node.Spec.Taints {
		if t.Effect != "NoSchedule" && t.Effect != "NoExecute" {
			continue
		}
		matched := false
		for _, tol := range pod.Spec.Tolerations {
			if tol.Operator == "Exists" && tol.Key == "" {
				matched = true
				break
			}
			if tol.Key == t.Key && (tol.Effect == "" || tol.Effect == t.Effect) {
				if tol.Operator == "Exists" || tol.Value == t.Value {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func parseCAdvisorThrottling(nodeName, raw, nsFilter string, thresholdPct float64) []types.ThrottleStat {
	type key struct{ ns, pod, container string }
	periods := map[key]float64{}
	throttled := map[key]float64{}

	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "container_cpu_cfs_") {
			continue
		}
		m := metricRegex.FindStringSubmatch(line)
		if len(m) != 4 {
			continue
		}
		metricName, rawLabels, rawVal := m[1], m[2], m[3]
		val, err := strconv.ParseFloat(rawVal, 64)
		if err != nil {
			continue
		}
		labels := map[string]string{}
		for _, lm := range labelRegex.FindAllStringSubmatch(rawLabels, -1) {
			labels[lm[1]] = lm[2]
		}
		ns, pod, ctr := labels["namespace"], labels["pod"], labels["container"]
		if pod == "" || ctr == "" || ctr == "POD" {
			continue
		}
		if nsFilter != "" && ns != nsFilter {
			continue
		}
		k := key{ns: ns, pod: pod, container: ctr}
		if metricName == "container_cpu_cfs_periods_total" {
			periods[k] += val
		} else if metricName == "container_cpu_cfs_throttled_periods_total" {
			throttled[k] += val
		}
	}

	var out []types.ThrottleStat
	for k, tot := range periods {
		if tot < 20 {
			continue
		}
		th := throttled[k]
		pct := (th / tot) * 100.0
		if pct >= thresholdPct {
			out = append(out, types.ThrottleStat{
				Namespace:        k.ns,
				Pod:              k.pod,
				Container:        k.container,
				Node:             nodeName,
				PeriodsTotal:     tot,
				ThrottledPeriods: th,
				ThrottledPct:     pct,
			})
		}
	}
	return out
}

func nonZero(v string) string {
	if v == "" || v == "0" {
		return ""
	}
	return v
}
