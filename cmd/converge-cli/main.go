package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/divergedev/converge/pkg/audit"
	"github.com/divergedev/converge/pkg/converge"
	"github.com/divergedev/converge/pkg/inspector"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: converge-cli <validate-trace|check-guard|check-dag|verify-audit|version> [args]")
		return 2
	}

	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, "converge dev")
		return 0
	case "validate-trace":
		return runValidateTrace(args[1:], stdout, stderr)
	case "check-guard":
		return runCheckGuard(args[1:], stdout, stderr)
	case "check-dag":
		return runCheckDAG(args[1:], stdout, stderr)
	case "verify-audit":
		return runVerifyAudit(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", args[0])
		return 2
	}
}

func runValidateTrace(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		fmt.Fprintln(stderr, "usage: converge-cli validate-trace <ndjson-path>")
		return 2
	}
	f, err := os.Open(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "open trace %q: %v\n", args[0], err)
		return 1
	}
	defer f.Close()

	events, err := converge.ParseNDJSONTrace(f)
	if err != nil {
		fmt.Fprintf(stderr, "parse trace: %v\n", err)
		return 1
	}
	if err := converge.ValidateControlPlaneTrace(events); err != nil {
		fmt.Fprintf(stderr, "invalid trace: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "valid trace (%d events)\n", len(events))
	return 0
}

type guardReport struct {
	ChangedFiles  []string                  `json:"changedFiles"`
	ProtectedHits []string                  `json:"protectedHits,omitempty"`
	DiffRuleHits  []converge.DiffContentHit `json:"diffRuleHits,omitempty"`
	Clean         bool                      `json:"clean"`
}

func runCheckGuard(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check-guard", flag.ContinueOnError)
	fs.SetOutput(stderr)
	extra := fs.String("extra-protected", "", "comma-separated extra protected path patterns")

	// Allow <diff-path> before or after flags so both invocations work smoothly.
	var diffPath string
	var flagArgs []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") || (len(flagArgs) > 0 && flagArgs[len(flagArgs)-1] == "--extra-protected") {
			flagArgs = append(flagArgs, a)
			continue
		}
		if diffPath == "" {
			diffPath = a
		} else {
			flagArgs = append(flagArgs, a)
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if diffPath == "" {
		rest := fs.Args()
		if len(rest) == 1 {
			diffPath = rest[0]
		}
	}
	if diffPath == "" {
		fmt.Fprintln(stderr, "usage: converge-cli check-guard <diff-path> [--extra-protected=a,b]")
		return 2
	}

	diffBytes, err := os.ReadFile(diffPath)
	if err != nil {
		fmt.Fprintf(stderr, "read diff %q: %v\n", diffPath, err)
		return 1
	}

	var extraPatterns []string
	for _, p := range strings.Split(*extra, ",") {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			extraPatterns = append(extraPatterns, trimmed)
		}
	}

	files := inspector.ExtractChangedFiles(diffBytes)
	protected := converge.CheckProtectedPaths(files, extraPatterns)
	diffHits := converge.CheckDiffContent(diffBytes, inspector.DefaultDiffContentRules())

	rep := guardReport{
		ChangedFiles:  files,
		ProtectedHits: protected,
		DiffRuleHits:  diffHits,
		Clean:         len(protected) == 0 && len(diffHits) == 0,
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
	if !rep.Clean {
		return 1
	}
	return 0
}

func runCheckDAG(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		fmt.Fprintln(stderr, "usage: converge-cli check-dag <plan.json>")
		return 2
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "read plan %q: %v\n", args[0], err)
		return 1
	}
	var steps []converge.RepoStep
	if err := json.Unmarshal(data, &steps); err != nil {
		fmt.Fprintf(stderr, "decode plan: %v\n", err)
		return 1
	}
	levels, err := converge.ValidateAndSortDAG(steps)
	if err != nil {
		fmt.Fprintf(stderr, "invalid DAG: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(levels)
	return 0
}

func runVerifyAudit(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		fmt.Fprintln(stderr, "usage: converge-cli verify-audit <ndjson-path>")
		return 2
	}
	f, err := os.Open(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "open audit log %q: %v\n", args[0], err)
		return 1
	}
	defer f.Close()

	n, err := audit.VerifyChain(f)
	if err != nil {
		fmt.Fprintf(stderr, "invalid audit chain: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "valid audit chain (%d records)\n", n)
	return 0
}
