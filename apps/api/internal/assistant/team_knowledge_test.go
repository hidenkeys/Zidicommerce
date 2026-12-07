package assistant

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/email"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	"strings"
	"testing"
)

func teamMember(t *testing.T, s *Service, a auth.CurrentUser, first, last, email string, owner bool) organization.OrganizationMembership {
	t.Helper()
	u := organization.User{ID: uuid.New(), Email: email, FirstName: first, LastName: last, Status: "active"}
	if email == "self@example.test" {
		u.ID = a.ID
	}
	if err := s.db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	m := organization.OrganizationMembership{ID: uuid.New(), OrganizationID: a.OrganizationID, UserID: u.ID, Role: authz.Viewer, Status: "active", IsOwner: owner, User: u}
	if u.ID == a.ID {
		m.Role = a.Role
	}
	if err := s.db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	return m
}
func TestTeamKnowledgePermissions(t *testing.T) {
	for _, role := range []authz.Role{authz.Viewer, authz.StoreManager, authz.StoreStaff, authz.SupportAgent, authz.MerchantAdmin} {
		for _, tool := range toolRegistry() {
			if tool.Name != "list_team" && !strings.HasPrefix(tool.Name, "draft_member_") && tool.Name != "draft_knowledge_add" {
				continue
			}
			args := map[string]any{}
			switch tool.Name {
			case "draft_member_invite":
				args = map[string]any{"email": "ada@example.test", "first_name": "Ada", "last_name": "Obi", "role": "viewer"}
			case "draft_member_update":
				args = map[string]any{"member": "Ada Obi", "status": "disabled"}
			case "draft_member_remove":
				args = map[string]any{"member": "Ada Obi"}
			case "draft_knowledge_add":
				args = map[string]any{"entries": []any{map[string]any{"kind": "faq", "title": "Opening", "content": "Every day"}}}
			}
			_, err := toolFor(auth.CurrentUser{Role: role}, tool.Name, args)
			if role.HasPermission(tool.Permission) {
				if err != nil {
					t.Fatal(role, tool.Name, err)
				}
			} else {
				status(t, err, 403)
			}
		}
	}
}
func TestMemberDraftGuardsAndApply(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	sess := sessionFor(t, s, a)
	self := teamMember(t, s, a, "Self", "Admin", "self@example.test", false)
	teamMember(t, s, a, "Owner", "Person", "owner@example.test", true)
	target := teamMember(t, s, a, "Ada", "Obi", "ada@example.test", false)
	teamMember(t, s, a, "Ada", "Obi", "another@example.test", false)
	for _, tc := range []struct {
		member string
		code   int
	}{{"Self Admin", 403}, {"Owner Person", 403}, {"Ada Obi", 400}, {"Missing", 400}} {
		_, err := s.prepare(ctx, a, sess, "draft_member_update", map[string]any{"member": tc.member, "role": "store_staff"})
		status(t, err, tc.code)
		if text, ok := toolError(err); !ok || text == "" {
			t.Fatal("no tool feedback")
		}
	}
	p, err := s.prepare(ctx, a, sess, "draft_member_update", map[string]any{"member": "ADA@example.test", "status": "disabled", "role": "store_staff"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.applyMutation(ctx, s.db, a, p); err != nil {
		t.Fatal(err)
	}
	s.db.First(&target, "id = ?", target.ID)
	if target.Status != "disabled" || target.Role != authz.StoreStaff {
		t.Fatal(target)
	}
	p, err = s.prepare(ctx, a, sess, "draft_member_remove", map[string]any{"member": "ada@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.applyMutation(ctx, s.db, a, p); err != nil {
		t.Fatal(err)
	}
	s.db.First(&target, "id = ?", target.ID)
	if target.Status != "removed" {
		t.Fatal(target)
	}
	p, err = s.prepare(ctx, a, sess, "draft_member_update", map[string]any{"member": "another@example.test", "status": "disabled"})
	if err != nil {
		t.Fatal(err)
	}
	s.db.Model(&self).Update("role", authz.Viewer)
	_, err = s.applyMutation(ctx, s.db, a, p)
	status(t, err, 403)
	s.db.Model(&self).Updates(map[string]any{"role": authz.MerchantAdmin, "status": "removed"})
	_, err = s.applyMutation(ctx, s.db, a, p)
	status(t, err, 403)
}

type teamMailer struct{ count int }

func (m *teamMailer) Send(_ email.Message) error { m.count++; return nil }
func TestMemberInviteAndListSafeFields(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	sess := sessionFor(t, s, a)
	teamMember(t, s, a, "Self", "Admin", "self@example.test", false)
	mailer := &teamMailer{}
	s.commerce.ConfigureNotifications(mailer, "https://admin.example.test", nil)
	p, err := s.prepare(ctx, a, sess, "draft_member_invite", map[string]any{"email": "new@example.test", "first_name": "New", "last_name": "Person", "role": "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.applyMutation(ctx, s.db, a, p); err != nil {
		t.Fatal(err)
	}
	if mailer.count != 1 {
		t.Fatal("invitation email was not sent")
	}
	var invitation organization.OrganizationInvitation
	if err = s.db.First(&invitation, "email = ?", "new@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if invitation.TokenHash == "" {
		t.Fatal("invite not created")
	}
	data, err := s.runRead(ctx, a, "list_team", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded(data))
	if !strings.Contains(text, "new@example.test") || strings.Contains(text, "token") || strings.Contains(text, "password") {
		t.Fatal(text)
	}
}
func TestKnowledgeAddCreatesActiveEntries(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	teamMember(t, s, a, "Self", "Admin", "self@example.test", false)
	if err := s.db.AutoMigrate(&bot.KnowledgeEntry{}); err != nil {
		t.Fatal(err)
	}
	b := bot.NewService(s.db)
	b.ConfigureKnowledgeEmbeddings(true)
	s.SetKnowledgeService(b)
	args := map[string]any{"entries": []any{map[string]any{"kind": "returns", "title": "Returns policy", "content": "Return within seven days."}, map[string]any{"kind": "faq", "title": "Delivery", "content": "We deliver daily."}}}
	p, err := s.prepare(ctx, a, sessionFor(t, s, a), "draft_knowledge_add", args)
	if err != nil {
		t.Fatal(err)
	}
	var count int64
	s.db.Model(&bot.KnowledgeEntry{}).Count(&count)
	if count != 0 {
		t.Fatal("draft mutated knowledge")
	}
	if _, err = s.applyMutation(ctx, s.db, a, p); err != nil {
		t.Fatal(err)
	}
	var entries []bot.KnowledgeEntry
	s.db.Find(&entries)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
	for _, e := range entries {
		if e.Status != "active" || e.EmbeddingStatus != bot.KnowledgeEmbeddingStatusPending {
			t.Fatal(e)
		}
	}
}
func TestKnowledgeTeamAttachmentRouting(t *testing.T) {
	for _, text := range []string{"Save this as knowledge", "our FAQ", "policy", "terms and conditions", "about my business", "save this as our about us", "save this business information", "return policy", "invite staff", "remove member", "team", "user role"} {
		for _, attachments := range [][]Attachment{nil, {{Name: "notes.pdf"}}} {
			if wantsImport(MessageInput{Text: text, Attachments: attachments}) {
				t.Fatalf("import routed %s", text)
			}
		}
	}
	if !wantsImport(MessageInput{Attachments: []Attachment{{Name: "menu.pdf"}}}) {
		t.Fatal("empty-text attachment must import")
	}
}

func TestKnowledgeAttachmentToolChatAndExplicitApply(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	teamMember(t, s, a, "Self", "Admin", "self@example.test", false)
	if err := s.db.AutoMigrate(&bot.KnowledgeEntry{}); err != nil {
		t.Fatal(err)
	}
	s.SetKnowledgeService(bot.NewService(s.db))
	s.options.Mock = false
	args := map[string]any{"entries": []any{map[string]any{"kind": "faq", "title": "Hours", "content": "Open daily"}}}
	f := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "knowledge", Type: "function", Function: provider.ToolCallFunction{Name: "draft_knowledge_add", Arguments: args}}}}}, {Message: provider.Message{Role: "assistant", Content: "Review your business knowledge."}}}}
	s.chat = f
	sess := sessionFor(t, s, a)
	turn, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "Save this as our FAQ", Attachments: []Attachment{upload("notes.docx", docxForKnowledge(t))}})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Proposal == nil || turn.Proposal.Kind != "knowledge_add" {
		t.Fatal("missing knowledge proposal")
	}
	latest := f.requests[0].Messages[len(f.requests[0].Messages)-1]
	if len(latest.Parts) < 2 {
		t.Fatal("attachments did not reach chat model")
	}
	var count int64
	s.db.Model(&bot.KnowledgeEntry{}).Count(&count)
	if count != 0 {
		t.Fatal("knowledge changed before Apply")
	}
	if _, err = s.Decide(ctx, a, turn.Proposal.ID, json.RawMessage(turn.Proposal.Payload), true); err != nil {
		t.Fatal(err)
	}
	s.db.Model(&bot.KnowledgeEntry{}).Where("status = ?", "active").Count(&count)
	if count != 1 {
		t.Fatal("Apply did not create knowledge")
	}
	edited := encoded(map[string]any{"entries": []any{map[string]any{"kind": "faq", "title": "Changed", "content": "Changed"}}})
	if _, err = mergeEdits("knowledge_add", turn.Proposal.Payload, edited); err == nil {
		t.Fatal("unexpected proposal edits accepted")
	}
}

func docxForKnowledge(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Open daily</w:t></w:r></w:p></w:body></w:document>`))
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
