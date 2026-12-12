package converge_test

import (
	"reflect"
	"testing"

	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/pkg/converge"
)

func TestProtoConversions_RoundTripAndNilSafety(t *testing.T) {
	if got := converge.WorkOrderFromProto(nil); !reflect.DeepEqual(got, converge.WorkOrder{}) {
		t.Fatalf("expected zero WorkOrder on nil proto, got %+v", got)
	}
	if got := converge.RepoStepFromProto(nil); !reflect.DeepEqual(got, converge.RepoStep{}) {
		t.Fatalf("expected zero RepoStep on nil proto, got %+v", got)
	}
	if got := converge.ProofBundleFromProto(nil); !reflect.DeepEqual(got, converge.ProofBundle{}) {
		t.Fatalf("expected zero ProofBundle on nil proto, got %+v", got)
	}

	wo := converge.WorkOrder{
		RunID:             "run-proto-1",
		Tier:              converge.AutonomyTier2MultiRepo,
		Priority:          converge.PriorityP0Security,
		Team:              "platform",
		Driver:            "agy",
		SourceRef:         "cve:CVE-2026-0001",
		TargetRepos:       []string{"platform/api", "platform/worker"},
		IntentSummary:     "upgrade tls dependency",
		BudgetCentsUSD:    250,
		MaxRepairAttempts: 3,
		AllowAutoMerge:    true,
	}
	pbWO := converge.WorkOrderToProto(wo)
	if pbWO.GetTier() != convergev1.AutonomyTier_AUTONOMY_TIER_2_MULTI_REPO || pbWO.GetPriority() != convergev1.Priority_PRIORITY_P0_SECURITY {
		t.Fatalf("unexpected proto enums: %+v", pbWO)
	}
	if rt := converge.WorkOrderFromProto(pbWO); !reflect.DeepEqual(rt, wo) {
		t.Fatalf("WorkOrder round-trip mismatch:\ngot:  %+v\nwant: %+v", rt, wo)
	}

	step := converge.RepoStep{
		RepoPath:           "platform/worker",
		DependsOn:          []string{"platform/api"},
		RequiredProofKinds: []string{"test", "ci", "tla_trace"},
	}
	if rt := converge.RepoStepFromProto(converge.RepoStepToProto(step)); !reflect.DeepEqual(rt, step) {
		t.Fatalf("RepoStep round-trip mismatch:\ngot:  %+v\nwant: %+v", rt, step)
	}

	bundle := converge.ProofBundle{
		RepoPath:              "platform/api",
		BaseSHA:               "base1",
		MainBaseSHA:           "main1",
		HeadSHA:               "head2",
		CISourceSHA:           "head2",
		CodemodOnly:           false,
		TouchedProtectedPaths: false,
		SpendCentsUSD:         42,
		Results: []converge.CriterionProof{
			{
				CriterionID: "unit-tests",
				ProofKind:   "test",
				Status:      converge.ProofProven,
				Summary:     "passed",
				Command:     "go test ./...",
				ArtifactURI: "artifacts/run-1/patch.diff",
				SHA256:      "deadbeef",
			},
		},
	}
	if rt := converge.ProofBundleFromProto(converge.ProofBundleToProto(bundle)); !reflect.DeepEqual(rt, bundle) {
		t.Fatalf("ProofBundle round-trip mismatch:\ngot:  %+v\nwant: %+v", rt, bundle)
	}
}
