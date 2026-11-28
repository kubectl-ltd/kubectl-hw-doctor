package kube

// Minimal Kubernetes Core v1 API structs needed for CPU/NUMA/GPU auditing.

type NodeList struct {
	Items []Node `json:"items"`
}

type Node struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		Taints []Taint `json:"taints"`
	} `json:"spec"`
	Status struct {
		Capacity    map[string]string `json:"capacity"`
		Allocatable map[string]string `json:"allocatable"`
		Conditions  []NodeCondition   `json:"conditions"`
	} `json:"status"`
}

type Taint struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Effect string `json:"effect"`
}

type NodeCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type PodList struct {
	Items []Pod `json:"items"`
}

type Pod struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
	Status   PodStatus  `json:"status"`
}

type ObjectMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type PodSpec struct {
	NodeName         string            `json:"nodeName"`
	RuntimeClassName *string           `json:"runtimeClassName"`
	NodeSelector     map[string]string `json:"nodeSelector"`
	Tolerations      []Toleration      `json:"tolerations"`
	Containers       []Container       `json:"containers"`
}

type Toleration struct {
	Key      string `json:"key"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Effect   string `json:"effect"`
}

type Container struct {
	Name      string               `json:"name"`
	Resources ResourceRequirements `json:"resources"`
}

type ResourceRequirements struct {
	Requests map[string]string `json:"requests"`
	Limits   map[string]string `json:"limits"`
}

type PodStatus struct {
	Phase             string            `json:"phase"`
	QOSClass          string            `json:"qosClass"`
	ContainerStatuses []ContainerStatus `json:"containerStatuses"`
}

type ContainerStatus struct {
	Name         string         `json:"name"`
	RestartCount int            `json:"restartCount"`
	State        ContainerState `json:"state"`
	LastState    ContainerState `json:"lastState"`
}

type ContainerState struct {
	Waiting    *StateReason `json:"waiting"`
	Terminated *StateReason `json:"terminated"`
}

type StateReason struct {
	Reason   string `json:"reason"`
	Message  string `json:"message"`
	ExitCode int    `json:"exitCode"`
}

type EventList struct {
	Items []Event `json:"items"`
}

type Event struct {
	Metadata       ObjectMeta `json:"metadata"`
	InvolvedObject struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"involvedObject"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

// KubeletConfigz maps /api/v1/nodes/<node>/proxy/configz
type KubeletConfigz struct {
	KubeletConfig struct {
		CPUManagerPolicy         string            `json:"cpuManagerPolicy"`
		CPUManagerPolicyOptions  map[string]string `json:"cpuManagerPolicyOptions"`
		TopologyManagerPolicy    string            `json:"topologyManagerPolicy"`
		TopologyManagerScope     string            `json:"topologyManagerScope"`
		MemoryManagerPolicy      string            `json:"memoryManagerPolicy"`
		ReservedSystemCPUs       string            `json:"reservedSystemCPUs"`
	} `json:"kubeletconfig"`
}
