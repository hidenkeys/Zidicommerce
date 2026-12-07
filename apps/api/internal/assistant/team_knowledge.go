package assistant

import (
	"context"
	"encoding/json"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	"gorm.io/gorm"
)

type KnowledgeService interface {
	CreateKnowledgeBatch(context.Context, *gorm.DB, auth.CurrentUser, []bot.KnowledgeEntryInput) ([]bot.KnowledgeEntry, error)
}

func (s *Service) SetKnowledgeService(service KnowledgeService) { s.knowledge = service }

type MemberInviteDraft struct {
	Email     string      `json:"email"`
	FirstName string      `json:"first_name"`
	LastName  string      `json:"last_name"`
	Role      string      `json:"role"`
	Stores    []string    `json:"stores,omitempty"`
	StoreIDs  []uuid.UUID `json:"store_ids,omitempty"`
}
type MemberDraft struct {
	MembershipID  uuid.UUID `json:"membership_id"`
	MemberName    string    `json:"member_name"`
	Email         string    `json:"email"`
	CurrentRole   string    `json:"current_role"`
	CurrentStatus string    `json:"current_status"`
	Role          string    `json:"role,omitempty"`
	Status        string    `json:"status,omitempty"`
}
type KnowledgeDraft struct {
	Entries []KnowledgeDraftEntry `json:"entries"`
}
type KnowledgeDraftEntry struct {
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

func (s *Service) listTeam(ctx context.Context, a auth.CurrentUser) (any, error) {
	members, err := s.commerce.ListMembers(ctx, a)
	if err != nil {
		return nil, err
	}
	rows := []any{}
	for _, m := range members {
		if m.Status != "active" && m.Status != "disabled" {
			continue
		}
		rows = append(rows, map[string]any{"full_name": strings.TrimSpace(m.User.FirstName + " " + m.User.LastName), "email": m.User.Email, "role": m.Role, "status": m.Status, "is_owner": m.IsOwner, "is_you": m.UserID == a.ID})
	}
	var invitations []organization.OrganizationInvitation
	if err := s.db.WithContext(ctx).Select("first_name,last_name,email,role").Where("organization_id = ? AND status = ? AND expires_at > ?", a.OrganizationID, "pending", s.now()).Find(&invitations).Error; err != nil {
		return nil, err
	}
	pending := []any{}
	for _, i := range invitations {
		pending = append(pending, map[string]any{"name": strings.TrimSpace(i.FirstName + " " + i.LastName), "email": i.Email, "role": i.Role})
	}
	return map[string]any{"members": rows, "pending_invitations": pending}, nil
}
func resolveMember(members []organization.OrganizationMembership, query string, actorID uuid.UUID) (organization.OrganizationMembership, error) {
	matches := []organization.OrganizationMembership{}
	candidates := []string{}
	for _, m := range members {
		if m.Status == "removed" {
			continue
		}
		name := strings.TrimSpace(m.User.FirstName + " " + m.User.LastName)
		candidates = append(candidates, name+" <"+m.User.Email+">")
		if strings.EqualFold(strings.TrimSpace(query), m.User.Email) || strings.EqualFold(strings.TrimSpace(query), name) {
			matches = append(matches, m)
		}
	}
	if len(matches) != 1 {
		return organization.OrganizationMembership{}, httperror.BadRequest("Member must match one exact email or full name. Candidates: " + strings.Join(candidates, ", "))
	}
	m := matches[0]
	if m.UserID == actorID {
		return m, httperror.Forbidden("You can't change your own role or access")
	}
	if m.IsOwner {
		return m, httperror.Forbidden("You can't change the workspace owner's role or access")
	}
	return m, nil
}
func (s *Service) prepareTeamKnowledge(ctx context.Context, a auth.CurrentUser, name string, args map[string]any) (any, error) {
	switch name {
	case "draft_member_invite":
		var d MemberInviteDraft
		if decodeArgs(args, &d) != nil {
			return nil, httperror.BadRequest("Invalid invitation")
		}
		d.Email = strings.ToLower(strings.TrimSpace(d.Email))
		d.FirstName = strings.TrimSpace(d.FirstName)
		d.LastName = strings.TrimSpace(d.LastName)
		if _, err := mail.ParseAddress(d.Email); err != nil || strings.ContainsAny(d.Email, " <>") || d.FirstName == "" || d.LastName == "" {
			return nil, httperror.BadRequest("Provide a valid email, first name, last name and role before inviting")
		}
		if len(d.Stores) > 0 {
			stores, err := s.commerce.ListStores(ctx, a)
			if err != nil {
				return nil, err
			}
			for _, name := range d.Stores {
				store, err := resolveStore(stores, name)
				if err != nil {
					return nil, err
				}
				d.StoreIDs = append(d.StoreIDs, store.ID)
			}
		}
		return d, nil
	case "draft_member_update", "draft_member_remove":
		var in struct {
			Member string `json:"member"`
			Role   string `json:"role"`
			Status string `json:"status"`
		}
		if decodeArgs(args, &in) != nil {
			return nil, httperror.BadRequest("Invalid member change")
		}
		if name == "draft_member_update" && in.Role == "" && in.Status == "" {
			return nil, httperror.BadRequest("Provide a new role or status")
		}
		members, err := s.commerce.ListMembers(ctx, a)
		if err != nil {
			return nil, err
		}
		m, err := resolveMember(members, in.Member, a.ID)
		if err != nil {
			return nil, err
		}
		return MemberDraft{MembershipID: m.ID, MemberName: strings.TrimSpace(m.User.FirstName + " " + m.User.LastName), Email: m.User.Email, CurrentRole: m.Role.String(), CurrentStatus: m.Status, Role: in.Role, Status: in.Status}, nil
	case "draft_knowledge_add":
		var d KnowledgeDraft
		if decodeArgs(args, &d) != nil {
			return nil, httperror.BadRequest("Invalid knowledge entries")
		}
		for _, e := range d.Entries {
			if strings.TrimSpace(e.Title) == "" || strings.TrimSpace(e.Content) == "" {
				return nil, httperror.BadRequest("Knowledge title and content are required")
			}
		}
		return d, nil
	}
	return nil, httperror.BadRequest("Unknown draft tool")
}
func (s *Service) applyTeamKnowledge(ctx context.Context, tx *gorm.DB, a auth.CurrentUser, p Proposal) (any, error) {
	commerce := s.commerce.WithDB(tx)
	switch p.Kind {
	case "member_invite":
		var d MemberInviteDraft
		if json.Unmarshal(p.Payload, &d) != nil {
			return nil, httperror.BadRequest("Invalid invitation draft")
		}
		invitation, _, err := commerce.InviteMember(ctx, a, core.InviteInput{Email: d.Email, FirstName: d.FirstName, LastName: d.LastName, Role: d.Role, StoreIDs: d.StoreIDs})
		if err != nil {
			return nil, err
		}
		return map[string]any{"kind": p.Kind, "applied": true, "email": invitation.Email}, nil
	case "member_update", "member_remove":
		var d MemberDraft
		if json.Unmarshal(p.Payload, &d) != nil || d.MembershipID == uuid.Nil {
			return nil, httperror.BadRequest("Invalid member draft")
		}
		if p.Kind == "member_remove" {
			_, err := commerce.RemoveMember(ctx, a, d.MembershipID)
			if err != nil {
				return nil, err
			}
		} else {
			_, err := commerce.UpdateMember(ctx, a, d.MembershipID, core.MemberUpdateInput{Role: d.Role, Status: d.Status})
			if err != nil {
				return nil, err
			}
		}
	case "knowledge_add":
		var d KnowledgeDraft
		if json.Unmarshal(p.Payload, &d) != nil {
			return nil, httperror.BadRequest("Invalid knowledge draft")
		}
		args := map[string]any{}
		_ = json.Unmarshal(p.Payload, &args)
		if _, err := toolFor(a, "draft_knowledge_add", args); err != nil {
			return nil, err
		}
		if s.knowledge == nil {
			return nil, httperror.BadRequest("Business knowledge is unavailable")
		}
		inputs := []bot.KnowledgeEntryInput{}
		for _, e := range d.Entries {
			inputs = append(inputs, bot.KnowledgeEntryInput{Kind: e.Kind, Title: e.Title, Answer: e.Content, Status: "active"})
		}
		entries, err := s.knowledge.CreateKnowledgeBatch(ctx, tx, a, inputs)
		if err != nil {
			return nil, err
		}
		return map[string]any{"kind": p.Kind, "applied": true, "count": len(entries)}, nil
	}
	return map[string]any{"kind": p.Kind, "applied": true}, nil
}
