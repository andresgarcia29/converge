package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"connectrpc.com/connect"
	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/pkg/auth"
	"github.com/divergedev/converge/pkg/residency"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Server) cellRegion() string {
	if s.cfg.Residency == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(s.cfg.Residency.CellRegion))
}

func (s *Server) vaultRegion() (string, error) {
	if s.cfg.Residency != nil && s.cfg.Residency.Mode == residency.ModeSovereignCell {
		r := s.cellRegion()
		if r == "" {
			return "", errors.New("sovereign_cell residency requires cell_region")
		}
		return r, nil
	}
	if r := s.cellRegion(); r != "" {
		return r, nil
	}
	return "default", nil
}

// ListConnectedOAuth lists non-secret metadata for the caller's cell-scoped delegated OAuth accounts.
func (s *Server) ListConnectedOAuth(ctx context.Context, req *connect.Request[convergev1.ListConnectedOAuthRequest]) (*connect.Response[convergev1.ListConnectedOAuthResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	dataRegion, regErr := s.vaultRegion()
	if regErr != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, regErr)
	}
	resp := &convergev1.ListConnectedOAuthResponse{
		DataRegion: s.cellRegion(),
	}
	if s.cfg.TokenVault == nil || strings.TrimSpace(p.ID) == "" {
		return connect.NewResponse(resp), nil
	}
	if metaVault, ok := s.cfg.TokenVault.(auth.MetadataTokenVault); ok {
		items, err := metaVault.ListConnectedMetadata(ctx, p.ID, dataRegion)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		resp.Accounts = make([]*convergev1.ConnectedOAuthAccount, 0, len(items))
		for _, item := range items {
			acct := &convergev1.ConnectedOAuthAccount{
				Connector:  item.Connector,
				DataRegion: item.DataRegion,
				Scopes:     slices.Clone(item.Scopes),
			}
			if !item.UpdatedAt.IsZero() {
				acct.UpdatedAt = timestamppb.New(item.UpdatedAt.UTC())
			}
			if !item.ExpiresAt.IsZero() {
				acct.ExpiresAt = timestamppb.New(item.ExpiresAt.UTC())
			}
			resp.Accounts = append(resp.Accounts, acct)
		}
		return connect.NewResponse(resp), nil
	}

	names, err := s.cfg.TokenVault.ListConnected(ctx, p.ID, dataRegion)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	sort.Strings(names)
	resp.Accounts = make([]*convergev1.ConnectedOAuthAccount, 0, len(names))
	for _, name := range names {
		resp.Accounts = append(resp.Accounts, &convergev1.ConnectedOAuthAccount{
			Connector:  name,
			DataRegion: dataRegion,
		})
	}
	return connect.NewResponse(resp), nil
}

// RevokeConnectedOAuth deletes the caller's cell-scoped delegated OAuth token.
// Requires an interactive human web session (plus same-origin CSRF enforcement on WEB_INTERACTIVE).
func (s *Server) RevokeConnectedOAuth(ctx context.Context, req *connect.Request[convergev1.RevokeConnectedOAuthRequest]) (*connect.Response[convergev1.RevokeConnectedOAuthResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	if p.Kind != auth.PrincipalHuman || p.Channel != auth.ChannelWebInteractive {
		msg := "HUMAN_CONFIRMATION_REQUIRED: revoking delegated OAuth connections requires an interactive human web session"
		if base := strings.TrimSpace(s.cfg.ConfirmationBaseURL); base != "" {
			msg = fmt.Sprintf("%s (confirm at: %s)", msg, base)
		}
		s.recordAuthzAudit(ctx, p, "oauth:revoke", strings.TrimSpace(req.Msg.GetConnector()), &authFailure{
			httpStatus:  http.StatusForbidden,
			connectCode: connect.CodePermissionDenied,
			code:        "HUMAN_CONFIRMATION_REQUIRED",
			err:         errors.New(msg),
		})
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New(msg))
	}

	connector := strings.TrimSpace(req.Msg.GetConnector())
	if connector == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("connector is required"))
	}
	if s.cfg.TokenVault == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("token vault not configured"))
	}

	dataRegion, regErr := s.vaultRegion()
	if regErr != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, regErr)
	}
	if err := s.cfg.TokenVault.DeleteConnectorToken(ctx, p.ID, dataRegion, connector); err != nil {
		if errors.Is(err, auth.ErrTokenNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("connected oauth account not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	s.recordAuthzAudit(ctx, p, "oauth:revoke", connector, nil)

	return connect.NewResponse(&convergev1.RevokeConnectedOAuthResponse{
		Revoked:    true,
		Connector:  connector,
		DataRegion: dataRegion,
	}), nil
}
