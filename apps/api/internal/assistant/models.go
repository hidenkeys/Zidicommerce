package assistant

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"time"
)

type Session struct {
	ID             uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	OrganizationID uuid.UUID `json:"-" gorm:"type:uuid"`
	UserID         uuid.UUID `json:"-" gorm:"type:uuid"`
	Surface        string    `json:"surface"`
	Page           string    `json:"page"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (Session) TableName() string { return "assistant_sessions" }

type Message struct {
	ID             uuid.UUID       `json:"id" gorm:"type:uuid;primaryKey"`
	SessionID      uuid.UUID       `json:"-" gorm:"type:uuid"`
	OrganizationID uuid.UUID       `json:"-" gorm:"type:uuid"`
	Role           string          `json:"role"`
	Content        string          `json:"content"`
	Attachments    json.RawMessage `json:"attachments" gorm:"type:jsonb"`
	ProposalID     *uuid.UUID      `json:"proposal_id" gorm:"type:uuid"`
	CreatedAt      time.Time       `json:"created_at"`
}

func (Message) TableName() string { return "assistant_messages" }

type Proposal struct {
	ID             uuid.UUID        `json:"id" gorm:"type:uuid;primaryKey"`
	OrganizationID uuid.UUID        `json:"-" gorm:"type:uuid"`
	SessionID      uuid.UUID        `json:"-" gorm:"type:uuid"`
	Kind           string           `json:"kind"`
	Status         string           `json:"status"`
	Summary        string           `json:"summary"`
	Payload        json.RawMessage  `json:"payload" gorm:"type:jsonb"`
	Permission     authz.Permission `json:"permission"`
	CreatedBy      uuid.UUID        `json:"-" gorm:"type:uuid"`
	ExpiresAt      time.Time        `json:"expires_at"`
	CreatedAt      time.Time        `json:"created_at"`
	AppliedAt      *time.Time       `json:"-"`
	AppliedBy      *uuid.UUID       `json:"-" gorm:"type:uuid"`
	Result         json.RawMessage  `json:"result" gorm:"type:jsonb"`
}

func (Proposal) TableName() string { return "assistant_proposals" }

type Usage struct {
	ID             uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	OrganizationID uuid.UUID `json:"-" gorm:"type:uuid"`
	UserID         uuid.UUID `json:"-" gorm:"type:uuid"`
	Feature        string    `json:"feature"`
	Model          string    `json:"model"`
	InputTokens    int       `json:"input_tokens"`
	OutputTokens   int       `json:"output_tokens"`
	CostUSD        float64   `json:"cost_usd" gorm:"type:numeric"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

func (Usage) TableName() string { return "assistant_ai_usage" }

type Attachment struct {
	Name string `json:"name"`
	Data string `json:"data"`
}
type AttachmentMetadata struct {
	Name  string `json:"name"`
	MIME  string `json:"mime"`
	Bytes int    `json:"bytes"`
}
type MessageInput struct {
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments"`
}
type Turn struct {
	Messages []Message `json:"messages"`
	Proposal *Proposal `json:"proposal,omitempty"`
}
type Tool struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Permission  authz.Permission `json:"-"`
	Mode        string           `json:"mode"`
	Risk        string           `json:"risk"`
}

var registry = []Tool{
	{"draft_catalogue_import", "Prepare a catalogue import for explicit human review; never apply it.", authz.PermissionCatalogueManage, "write", "low"},
	{"list_catalogue", "Read categories, products, variants and prices.", authz.PermissionCatalogueView, "read", "low"},
	{"list_stores", "Read stores accessible to the current user.", authz.PermissionStoresView, "read", "low"},
}

func Capabilities(role authz.Role) []Tool {
	tools := []Tool{}
	for _, t := range registry {
		if role.HasPermission(t.Permission) {
			tools = append(tools, t)
		}
	}
	return tools
}

// Policy maps assistant tools onto the existing runtime authorization vocabulary.
func (t Tool) Policy() authz.RuntimeActionPolicy {
	policy := authz.RuntimeActionPolicy{Action: t.Name, Permission: t.Permission, Mode: authz.RuntimeActionRead, Class: authz.RuntimeActionClassRead, Confirmation: authz.RuntimeActionConfirmationNone}
	if t.Mode == "write" {
		policy.Mode = authz.RuntimeActionWrite
		policy.Class = authz.RuntimeActionClassCommerceMutation
		policy.Confirmation = authz.RuntimeActionConfirmationHumanReview
	}
	return policy
}
