package converge

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	// ErrCyclicDependency indicates a cycle in a multi-repository execution plan.
	ErrCyclicDependency = errors.New("cyclic dependency in execution plan")
	// ErrUnknownDependency indicates a RepoStep depends on a repo not present in the plan.
	ErrUnknownDependency = errors.New("unknown upstream dependency in execution plan")
	// ErrDuplicateRepoStep indicates two RepoSteps declare the same repository path.
	ErrDuplicateRepoStep = errors.New("duplicate repository step in execution plan")
)

// RepoStep describes a single repository execution node in an ExecutionPlan DAG.
type RepoStep struct {
	RepoPath           string
	DependsOn          []string
	RequiredProofKinds []string
}

// ValidateAndSortDAG validates an acyclic repository dependency graph using Kahn's
// algorithm and returns deterministic lexicographically-sorted topological execution levels.
// Each level can execute concurrently once all earlier levels have converged.
func ValidateAndSortDAG(steps []RepoStep) ([][]RepoStep, error) {
	if len(steps) == 0 {
		return nil, nil
	}

	byRepo := make(map[string]RepoStep, len(steps))
	inDegree := make(map[string]int, len(steps))
	dependents := make(map[string][]string, len(steps))

	for _, s := range steps {
		repo := strings.TrimSpace(s.RepoPath)
		if repo == "" {
			return nil, fmt.Errorf("%w: empty repo_path", ErrUnknownDependency)
		}
		if _, exists := byRepo[repo]; exists {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateRepoStep, repo)
		}
		s.RepoPath = repo
		byRepo[repo] = s
		inDegree[repo] = 0
	}

	for repo, s := range byRepo {
		seenDep := make(map[string]bool, len(s.DependsOn))
		cleanDeps := make([]string, 0, len(s.DependsOn))
		for _, rawDep := range s.DependsOn {
			dep := strings.TrimSpace(rawDep)
			if dep == "" {
				continue
			}
			if dep == repo {
				return nil, fmt.Errorf("%w: self-dependency on %s", ErrCyclicDependency, repo)
			}
			if _, exists := byRepo[dep]; !exists {
				return nil, fmt.Errorf("%w: %s depends on missing %s", ErrUnknownDependency, repo, dep)
			}
			if seenDep[dep] {
				continue
			}
			seenDep[dep] = true
			cleanDeps = append(cleanDeps, dep)
			inDegree[repo]++
			dependents[dep] = append(dependents[dep], repo)
		}
		sort.Strings(cleanDeps)
		s.DependsOn = cleanDeps
		byRepo[repo] = s
	}

	var ready []string
	for repo, deg := range inDegree {
		if deg == 0 {
			ready = append(ready, repo)
		}
	}
	sort.Strings(ready)

	var levels [][]RepoStep
	visited := 0
	for len(ready) > 0 {
		sort.Strings(ready)
		level := make([]RepoStep, 0, len(ready))
		var nextReady []string
		for _, repo := range ready {
			visited++
			level = append(level, byRepo[repo])
			deps := dependents[repo]
			sort.Strings(deps)
			for _, child := range deps {
				inDegree[child]--
				if inDegree[child] == 0 {
					nextReady = append(nextReady, child)
				}
			}
		}
		levels = append(levels, level)
		ready = nextReady
	}

	if visited != len(byRepo) {
		var stuck []string
		for repo, deg := range inDegree {
			if deg > 0 {
				stuck = append(stuck, repo)
			}
		}
		sort.Strings(stuck)
		return nil, fmt.Errorf("%w: unresolved nodes %v", ErrCyclicDependency, stuck)
	}

	return levels, nil
}
