package render

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/kubectl-ltd/kubectl-hw-doctor/pkg/types"
)

const (
	cReset  = "\033[0m"
	cBold   = "\033[1m"
	cRed    = "\033[31m"
	cYellow = "\033[33m"
	cCyan   = "\033[36m"
	cGreen  = "\033[32m"
	cDim    = "\033[2m"
)

func colorize(noColor bool, code, s string) string {
	if noColor {
		return s
	}
	return code + s + cReset
}

// Write outputs the diagnostic report in table, json, or markdown format.
func Write(w io.Writer, rep types.Report, format string, noColor bool) error {
	switch strings.ToLower(format) {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	case "md", "markdown":
		writeMarkdown(w, rep)
		return nil
	default:
		writeTable(w, rep, noColor)
		return nil
	}
}

func writeTable(w io.Writer, rep types.Report, nc bool) {
	fmt.Fprintf(w, "\n%s %s\n",
		colorize(nc, cBold+cCyan, "⚡ kubectl hw-doctor"),
		colorize(nc, cDim, fmt.Sprintf("• Context: %s • Mode: %s • by KubeCTL Ltd (https://kubectl.ltd)", rep.ClusterContext, strings.ToUpper(rep.Mode))),
	)
	fmt.Fprintln(w, strings.Repeat("─", 98))

	// 1. Node Hardware & Topology Table
	fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, "1. NODE SILICON, NUMA TOPOLOGY & GPU INVENTORY"))
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NODE\tCPUs\tCPU-MGR\tTOPOLOGY-MGR\tRSVD-CPUs\t1Gi-HP\tGPU MODEL\tGPUs\tSHARING")
	for _, n := range rep.Nodes {
		hp := n.HugePages1GiCap
		if hp == "" {
			hp = "-"
		}
		rsvd := n.ReservedSystemCPUs
		if rsvd == "" {
			rsvd = "-"
		}
		gpuMod := n.GPUModel
		if gpuMod == "" {
			gpuMod = "-"
		}
		gpuUsage := "-"
		if n.GPUAllocatable > 0 || n.GPUCapacity > 0 {
			gpuUsage = fmt.Sprintf("%d/%d", n.GPUAllocated, n.GPUAllocatable)
		}
		sharing := n.GPUSharingMode
		if sharing == "" {
			sharing = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			n.Name, n.CPUAllocatable, n.CPUManagerPolicy, n.TopologyManagerPolicy, rsvd, hp, gpuMod, gpuUsage, sharing)
	}
	tw.Flush()

	// 2. Live CFS Throttling Table (if any)
	if len(rep.Throttled) > 0 {
		fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, "2. LIVE KUBELET cADVISOR CFS CPU THROTTLING (NO PROMETHEUS REQUIRED)"))
		tw2 := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw2, "NAMESPACE\tPOD\tCONTAINER\tNODE\tTHROTTLED %\tPERIODS")
		for _, t := range rep.Throttled {
			pctStr := fmt.Sprintf("%.1f%%", t.ThrottledPct)
			if t.ThrottledPct >= 25.0 {
				pctStr = colorize(nc, cRed+cBold, pctStr)
			} else {
				pctStr = colorize(nc, cYellow, pctStr)
			}
			fmt.Fprintf(tw2, "%s\t%s\t%s\t%s\t%s\t%.0f/%.0f\n",
				t.Namespace, t.Pod, t.Container, t.Node, pctStr, t.ThrottledPeriods, t.PeriodsTotal)
		}
		tw2.Flush()
	}

	// 3. Diagnostic Findings
	fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, "3. DIAGNOSTIC FINDINGS & REMEDIATIONS"))
	if len(rep.Findings) == 0 {
		fmt.Fprintf(w, "  %s Zero CPU/NUMA/GPU anomalies detected! Cluster hardware alignment looks healthy.\n\n", colorize(nc, cGreen+cBold, "✔ PASS"))
		return
	}

	for i, f := range rep.Findings {
		badge := colorize(nc, cCyan, "[INFO]")
		switch f.Severity {
		case types.SeverityCritical:
			badge = colorize(nc, cRed+cBold, "[CRITICAL]")
		case types.SeverityWarning:
			badge = colorize(nc, cYellow+cBold, "[WARNING] ")
		}
		fmt.Fprintf(w, "\n  %d. %s %s (%s) — %s\n", i+1, badge, colorize(nc, cBold, f.Code), f.Domain, colorize(nc, cCyan, f.Resource))
		fmt.Fprintf(w, "     • Symptom: %s\n", f.Message)
		fmt.Fprintf(w, "     • Fix:     %s\n", f.Recommendation)
		if f.DocURL != "" {
			fmt.Fprintf(w, "     • Guide:   %s\n", colorize(nc, cDim, f.DocURL))
		}
	}

	fmt.Fprintln(w, "\n"+strings.Repeat("─", 98))
	fmt.Fprintf(w, "Summary: %d Nodes (%d Static-CPU, %d GPU Nodes, %d/%d GPUs Allocated) | Findings: %s, %s, %s\n\n",
		rep.Summary.TotalNodes,
		rep.Summary.StaticCPUNodes,
		rep.Summary.GPUNodes,
		rep.Summary.AllocatedGPUs,
		rep.Summary.TotalGPUs,
		colorize(nc, cRed+cBold, fmt.Sprintf("%d Critical", rep.Summary.CriticalCount)),
		colorize(nc, cYellow+cBold, fmt.Sprintf("%d Warning", rep.Summary.WarningCount)),
		colorize(nc, cCyan, fmt.Sprintf("%d Info", rep.Summary.InfoCount)),
	)
}

func writeMarkdown(w io.Writer, rep types.Report) {
	fmt.Fprintf(w, "# kubectl hw-doctor Report (`%s`)\n\n", rep.ClusterContext)
	fmt.Fprintf(w, "- **Mode:** `%s`\n- **Nodes:** %d (%d GPU nodes, %d/%d GPUs allocated)\n- **Findings:** %d Critical, %d Warning, %d Info\n\n",
		rep.Mode, rep.Summary.TotalNodes, rep.Summary.GPUNodes, rep.Summary.AllocatedGPUs, rep.Summary.TotalGPUs,
		rep.Summary.CriticalCount, rep.Summary.WarningCount, rep.Summary.InfoCount)

	fmt.Fprintln(w, "## Node Silicon & Topology")
	fmt.Fprintln(w, "| Node | CPUs | CPUManager | TopologyManager | Rsvd CPUs | 1Gi HP | GPU Model | GPUs | Sharing |")
	fmt.Fprintln(w, "| :--- | :---: | :---: | :---: | :---: | :---: | :--- | :---: | :--- |")
	for _, n := range rep.Nodes {
		gpuUsage := "-"
		if n.GPUAllocatable > 0 {
			gpuUsage = fmt.Sprintf("%d/%d", n.GPUAllocated, n.GPUAllocatable)
		}
		fmt.Fprintf(w, "| `%s` | %s | `%s` | `%s` | `%s` | %s | %s | %s | %s |\n",
			n.Name, n.CPUAllocatable, n.CPUManagerPolicy, n.TopologyManagerPolicy,
			emptyDash(n.ReservedSystemCPUs), emptyDash(n.HugePages1GiCap), emptyDash(n.GPUModel), gpuUsage, emptyDash(n.GPUSharingMode))
	}

	fmt.Fprintln(w, "\n## Diagnostic Findings")
	for _, f := range rep.Findings {
		fmt.Fprintf(w, "- **[%s] `%s`** (`%s`): %s  \n  *Fix:* %s ([Blueprint](%s))\n",
			f.Severity, f.Code, f.Resource, f.Message, f.Recommendation, f.DocURL)
	}
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
