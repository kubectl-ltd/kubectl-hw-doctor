# ⚡ `kubectl hw-doctor`

**Zero-agent Kubernetes CLI plugin to diagnose CPU Pinning, NUMA alignment, live CFS CPU Throttling (without Prometheus), and NVIDIA/AMD GPU cluster bottlenecks.**

Built & maintained by the Principal SRE team at **[KubeCTL Ltd](https://kubectl.ltd)**.

---

## Why `kubectl hw-doctor`?

Existing `kubectl` plugins (`gpu-top`, `gpugo`, `view-allocations`) act like `htop` dashboards *when workloads are already healthy*. None of them answer **why** your hardware-accelerated cluster is misbehaving or wasting money:

1. **CPU, NUMA & Real-Time CFS Throttling (`kubectl hw-doctor cpu`)** — *First of its kind for Krew:*
   - Queries `/api/v1/nodes/<node>/proxy/configz` directly to verify active `cpuManagerPolicy` (`static` vs `none`), `topologyManagerPolicy` (`single-numa-node`), `full-pcpus-only`, and `reservedSystemCPUs`.
   - Scrapes `/api/v1/nodes/<node>/proxy/metrics/cadvisor` directly from Kubelet (**no Prometheus installation required!**) to flag containers suffering hidden **CFS CPU throttling**.
   - Catches **"fake-pinned" latency-critical Pods** silently pushed into the shared CFS pool due to `Burstable` QoS or fractional millicore limits (`2500m` instead of integer `3`), plus stranded `1Gi` HugePages.

2. **GPU Pending, NVML & Xid Doctor (`kubectl hw-doctor gpu`):**
   - Pinpoints exact root causes for **`Pending` GPU Pods**: multi-node GPU fragmentation deadlocks, missing `nvidia.com/gpu` taint tolerations, missing `RuntimeClass: nvidia`, or exhausted capacity.
   - Scans container crash states, Node conditions, and cluster events for **`Failed to initialize NVML: Driver/library version mismatch`**, **`CUDA out of memory`**, and fatal hardware **`Xid 79 / 48 / 63 / 74`** faults.
   - Detects whole-GPU underutilization where **NVIDIA MIG**, **Time-Slicing**, or **Kubernetes DRA** is not configured.

---

## Quick Start & Installation

### Via Krew (once published to `krew-index`)
```bash
kubectl krew install hw-doctor
kubectl hw-doctor
```

### Build from Source (Go 1.23+, ~4 MB static binary, zero `client-go` bloat)
```bash
git clone https://github.com/kubectl-ltd/kubectl-hw-doctor.git
cd kubectl-hw-doctor
go build -o kubectl-hw_doctor ./cmd/kubectl-hw_doctor
sudo mv kubectl-hw_doctor /usr/local/bin/

# Run full CPU + GPU diagnostic on your current kubeconfig context:
kubectl hw-doctor

# Or preview the built-in Bare-Metal HFT + H100/L40S demo cluster immediately:
kubectl hw-doctor --demo
```

---

## Usage & Output Formats

```bash
# Full cluster audit (CPU/NUMA + GPU/AI)
kubectl hw-doctor

# Only CPU pinning, NUMA alignment & live cAdvisor CFS throttling
kubectl hw-doctor cpu --throttle-threshold 3.0

# Only GPU Pending root-cause, NVML/Xid faults & MIG/Time-Slicing check
kubectl hw-doctor gpu -n ai-prod

# Export structured JSON or Markdown report for CI / Slack / PRs
kubectl hw-doctor -o json > audit.json
kubectl hw-doctor -o markdown > audit.md
```

---

## Engineering Reference Blueprints

Every diagnostic code emitted by `kubectl hw-doctor` links directly to vendor-neutral remediation blueprints:

- **[Kubernetes CPU Pinning, IRQ Isolation & High-Frequency Tuning (2026)](https://kubectl.ltd/kubernetes-cpu-pinning-irq-isolation-low-latency.html)**
- **[Kubernetes GPU Problems & Solutions: MIG, Time-Slicing, NVML & DRA](https://kubectl.ltd/kubernetes-gpu-sharing-troubleshooting-guide.html)**
- **[VMware to Kubernetes Migration Guide (KubeVirt & Bare-Metal)](https://kubectl.ltd/vmware-to-kubernetes-migration-guide.html)**
- **[KubeVirt vs Proxmox vs VMware 3-Year TCO Benchmark](https://kubectl.ltd/kubevirt-vs-proxmox-vs-vmware.html)**

---

## License

Apache License 2.0 — Copyright © 2026 [KubeCTL Ltd](https://kubectl.ltd).
