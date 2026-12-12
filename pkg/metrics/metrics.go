package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// Registry maintains thread-safe counters exported in Prometheus text exposition format.
type Registry struct {
	mu               sync.Mutex
	runOutcomes      map[string]int64
	autoMergeDenials map[string]int64
	vcsRequests      map[string]int64
	egressRequests   map[string]int64
	llmTokens        map[string]int64
}

// NewRegistry creates an initialized Prometheus metrics Registry.
func NewRegistry() *Registry {
	return &Registry{
		runOutcomes:      make(map[string]int64),
		autoMergeDenials: make(map[string]int64),
		vcsRequests:      make(map[string]int64),
		egressRequests:   make(map[string]int64),
		llmTokens:        make(map[string]int64),
	}
}

// IncRunOutcome increments converge_runs_total{outcome="..."}.
func (r *Registry) IncRunOutcome(outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runOutcomes[outcome]++
}

// IncAutoMergeDenial increments converge_automerge_denials_total{reason="..."}.
func (r *Registry) IncAutoMergeDenial(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.autoMergeDenials[reason]++
}

// IncVCSRequest increments converge_vcs_requests_total{provider="...",status="..."}.
func (r *Registry) IncVCSRequest(provider, status string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := provider + "\x00" + status
	r.vcsRequests[key]++
}

// IncEgressRequest increments converge_egress_requests_total{status="..."}.
func (r *Registry) IncEgressRequest(status string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.egressRequests[status]++
}

// AddTokens adds count to converge_llm_tokens_total{kind="..."}.
func (r *Registry) AddTokens(kind string, count int64) {
	if count <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.llmTokens[kind] += count
}

// Render returns deterministic Prometheus text exposition output for all recorded counters.
func (r *Registry) Render() string {
	r.mu.Lock()
	runSnap := copyMap(r.runOutcomes)
	denialSnap := copyMap(r.autoMergeDenials)
	vcsSnap := copyMap(r.vcsRequests)
	egressSnap := copyMap(r.egressRequests)
	tokenSnap := copyMap(r.llmTokens)
	r.mu.Unlock()

	var b strings.Builder
	writeCounterSingleLabel(&b, "converge_runs_total", "Terminal repository task outcomes.", "outcome", runSnap)
	writeCounterSingleLabel(&b, "converge_automerge_denials_total", "Auto-merge gate denials partitioned by reason.", "reason", denialSnap)
	writeCounterTwoLabels(&b, "converge_vcs_requests_total", "VCS API requests partitioned by provider and status.", "provider", "status", vcsSnap)
	writeCounterSingleLabel(&b, "converge_egress_requests_total", "Egress proxy requests partitioned by HTTP/gate status.", "status", egressSnap)
	writeCounterSingleLabel(&b, "converge_llm_tokens_total", "LLM tokens observed across builder telemetry.", "kind", tokenSnap)
	return b.String()
}

// ServeHTTP serves Prometheus metrics on GET and rejects other methods with 405 Method Not Allowed.
func (r *Registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(r.Render()))
}

func copyMap(src map[string]int64) map[string]int64 {
	dst := make(map[string]int64, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func writeCounterSingleLabel(b *strings.Builder, name, help, labelKey string, data map[string]int64) {
	fmt.Fprintf(b, "# HELP %s %s\n", name, help)
	fmt.Fprintf(b, "# TYPE %s counter\n", name)
	keys := sortedKeys(data)
	for _, k := range keys {
		fmt.Fprintf(b, "%s{%s=\"%s\"} %d\n", name, labelKey, escapeLabelValue(k), data[k])
	}
}

func writeCounterTwoLabels(b *strings.Builder, name, help, key1, key2 string, data map[string]int64) {
	fmt.Fprintf(b, "# HELP %s %s\n", name, help)
	fmt.Fprintf(b, "# TYPE %s counter\n", name)
	keys := sortedKeys(data)
	for _, k := range keys {
		v1, v2, _ := strings.Cut(k, "\x00")
		fmt.Fprintf(b, "%s{%s=\"%s\",%s=\"%s\"} %d\n", name, key1, escapeLabelValue(v1), key2, escapeLabelValue(v2), data[k])
	}
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var labelEscaper = strings.NewReplacer(
	`\`, `\\`,
	`"`, `\"`,
	"\n", `\n`,
)

func escapeLabelValue(s string) string {
	return labelEscaper.Replace(s)
}
