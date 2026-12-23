package api

import (
	"context"
	"net/http"

	connect "connectrpc.com/connect"

	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/pkg/converge"
)

// ModelEffort is one reasoning setting of a model. Model is the exact value the
// host's driver accepts, sent back as RepoTaskSpec.model.
type ModelEffort struct {
	Label string
	Model string
}

// ModelOption is a model that callers may select for a work order.
type ModelOption struct {
	ID       string
	Label    string
	Provider string
	Driver   string
	Efforts  []ModelEffort
}

// ModelLister lists the models the host's driver and LLM gateway can both serve.
type ModelLister interface {
	ListModels(ctx context.Context) ([]ModelOption, error)
}

// GetWorkOrderOptions lists the selectable models and the defaults for new work orders.
func (s *Server) GetWorkOrderOptions(ctx context.Context, req *connect.Request[convergev1.GetWorkOrderOptionsRequest]) (*connect.Response[convergev1.GetWorkOrderOptionsResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	if _, err := s.authenticateConnect(ctx, hdr); err != nil {
		return nil, err
	}

	out := &convergev1.GetWorkOrderOptionsResponse{
		DefaultModel:          s.cfg.DefaultModel,
		DefaultBudgetCentsUsd: int32(max(s.cfg.DefaultBudgetCentsUSD, 0)),
	}
	if s.cfg.ModelLister == nil {
		return connect.NewResponse(out), nil
	}
	models, err := s.cfg.ModelLister.ListModels(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	for _, m := range models {
		if len(m.Efforts) == 0 {
			continue
		}
		opt := &convergev1.ModelOption{Id: m.ID, Label: m.Label, Provider: m.Provider, Driver: m.Driver}
		for _, e := range m.Efforts {
			opt.Efforts = append(opt.Efforts, &convergev1.ModelEffortOption{Label: e.Label, Model: e.Model})
		}
		out.Models = append(out.Models, opt)
	}
	return connect.NewResponse(out), nil
}

// applyDefaultBudget runs before authorization, so the role's budget limit also
// covers the default.
func (s *Server) applyDefaultBudget(order *converge.WorkOrder, codemodOnly bool) {
	if !codemodOnly && order.BudgetCentsUSD <= 0 && s.cfg.DefaultBudgetCentsUSD > 0 {
		order.BudgetCentsUSD = s.cfg.DefaultBudgetCentsUSD
	}
}

func (s *Server) applySubmitDefaults(req *SubmitRequest) {
	if req.Task != nil {
		s.applyDefaultBudget(&req.Task.Order, req.Task.CodemodOnly)
	}
	if req.Fleet != nil {
		s.applyDefaultBudget(&req.Fleet.Order, req.Fleet.CodemodOnly)
	}
	if req.Factory != nil {
		s.applyDefaultBudget(&req.Factory.Order, req.Factory.CodemodOnly)
	}
}
