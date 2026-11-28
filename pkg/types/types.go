package types

// Severity represents diagnostic finding severity.
type Severity string

const (
	SeverityCritical Severity = "CRITICAL"
	SeverityWarning  Severity = "WARNING"
	SeverityInfo     Severity = "INFO"
)

// Domain represents hardware subsystem domain.
type Domain string

const (
	DomainCPU Domain = "CPU/NUMA"
	DomainGPU Domain = "GPU/AI"
)

// NodeSummary holds hardware, Kubelet topology, HugePages, and GPU state per node.
type NodeSummary struct {
	Name                  string            `json:"name"`
	CPUCapacity           string            `json:"cpuCapacity"`
	CPUAllocatable        string            `json:"cpuAllocatable"`
	CPUManagerPolicy      string            `json:"cpuManagerPolicy"`
	FullPCPUsOnly         string            `json:"fullPCPUsOnly,omitempty"`
	TopologyManagerPolicy string            `json:"topologyManagerPolicy"`
	MemoryManagerPolicy   string            `json:"memoryManagerPolicy,omitempty"`
	ReservedSystemCPUs    string            `json:"reservedSystemCPUs,omitempty"`
	HugePages1GiCap       string            `json:"hugePages1GiCapacity,omitempty"`
	HugePages2MiCap       string            `json:"hugePages2MiCapacity,omitempty"`
	GPUModel              string            `json:"gpuModel,omitempty"`
	GPUCapacity           int64             `json:"gpuCapacity"`
	GPUAllocatable        int64             `json:"gpuAllocatable"`
	GPUAllocated          int64             `json:"gpuAllocated"`
	GPUSharingMode        string            `json:"gpuSharingMode,omitempty"` // MIG, Time-Slicing (xN), None
	Taints                []string          `json:"taints,omitempty"`
	Labels                map[string]string `json:"labels,omitempty"`
}

// ThrottleStat holds container CFS CPU throttling telemetry read directly from Kubelet cAdvisor.
type ThrottleStat struct {
	Namespace        string  `json:"namespace"`
	Pod              string  `json:"pod"`
	Container        string  `json:"container"`
	Node             string  `json:"node"`
	PeriodsTotal     float64 `json:"periodsTotal"`
	ThrottledPeriods float64 `json:"throttledPeriods"`
	ThrottledPct     float64 `json:"throttledPercent"`
}

// Finding represents an actionable hardware/scheduling diagnostic issue.
type Finding struct {
	Severity       Severity `json:"severity"`
	Domain         Domain   `json:"domain"`
	Code           string   `json:"code"`
	Resource       string   `json:"resource"`
	Message        string   `json:"message"`
	Recommendation string   `json:"recommendation"`
	DocURL         string   `json:"docUrl,omitempty"`
}

// Report aggregates the complete cluster hardware audit.
type Report struct {
	ClusterContext string         `json:"clusterContext"`
	GeneratedAt    string         `json:"generatedAt"`
	Mode           string         `json:"mode"` // all, cpu, gpu
	Nodes          []NodeSummary  `json:"nodes"`
	Throttled      []ThrottleStat `json:"throttledContainers,omitempty"`
	Findings       []Finding      `json:"findings"`
	Summary        ReportSummary  `json:"summary"`
}

type ReportSummary struct {
	TotalNodes     int   `json:"totalNodes"`
	GPUNodes       int   `json:"gpuNodes"`
	TotalGPUs      int64 `json:"totalGPUs"`
	AllocatedGPUs  int64 `json:"allocatedGPUs"`
	StaticCPUNodes int   `json:"staticCPUNodes"`
	CriticalCount  int   `json:"criticalCount"`
	WarningCount   int   `json:"warningCount"`
	InfoCount      int   `json:"infoCount"`
}
