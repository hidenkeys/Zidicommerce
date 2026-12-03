package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func experienceFixture(t *testing.T) (*Service, auth.CurrentUser) {
	s, a := fixture(t)
	if err := s.db.AutoMigrate(&core.Channel{}, &bot.Bot{}, &bot.BotVersion{}, &bot.Step{}, &bot.Question{}, &bot.Action{}, &bot.Condition{}, &bot.Variable{}, &bot.VersionModule{}, &bot.Integration{}, &bot.PublishedSnapshot{}, &bot.JourneyBinding{}, &bot.JourneyFlowDeployment{}); err != nil {
		t.Fatal(err)
	}
	return s, a
}
func experienceArgs() map[string]any {
	return map[string]any{"mode": "guided_questions", "name": "Cake enquiry", "purpose": "Collect cake preferences", "description": "Ask about cake preferences", "entry_keyword": "cake", "template_id": "custom"}
}
func TestExperienceArgumentsPermissionsAndActions(t *testing.T) {
	s, a := experienceFixture(t)
	args := experienceArgs()
	if _, err := toolFor(a, "draft_experience", args); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]any{{"mode": "invalid"}, {"unknown": true}} {
		x := experienceArgs()
		for k, v := range bad {
			x[k] = v
		}
		if _, err := toolFor(a, "draft_experience", x); err == nil {
			t.Fatal("bad params accepted")
		}
	}
	for _, role := range []authz.Role{authz.StoreManager, authz.Viewer} {
		b := a
		b.Role = role
		_, err := s.prepare(context.Background(), b, Session{}, "draft_experience", args)
		status(t, err, 403)
		_, err = s.applyMutation(context.Background(), s.db, b, Proposal{Kind: "experience_draft", Permission: authz.PermissionBotManage})
		status(t, err, 403)
	}
	for _, key := range []string{"X", "a", "with space", "thirty_one_characters_long_abcdef"} {
		x := experienceArgs()
		x["entry_keyword"] = key
		_, err := s.prepare(context.Background(), a, Session{}, "draft_experience", x)
		status(t, err, 400)
	}
	x := experienceArgs()
	x["connection_id"] = uuid.NewString()
	_, err := s.prepare(context.Background(), a, Session{}, "draft_experience", x)
	status(t, err, 400)
	for _, href := range []string{"/journeys", "/journeys/" + uuid.NewString()} {
		if validateActions([]Action{{Label: "Open", Href: href}}) != nil {
			t.Fatal(href)
		}
	}
	for _, href := range []string{"/journeys/nope", "/journeys/" + uuid.NewString() + "/publish", "https://example.com/journeys", "/journeys/../team"} {
		if validateActions([]Action{{Label: "Open", Href: href}}) == nil {
			t.Fatal(href)
		}
	}
}
func TestExperienceApplyAndStaleDraft(t *testing.T) {
	s, a := experienceFixture(t)
	ctx := context.Background()
	sess := sessionFor(t, s, a)
	p, err := s.prepare(ctx, a, sess, "draft_experience", experienceArgs())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	applied, err := s.Decide(ctx, a, p.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		JourneyID uuid.UUID `json:"journey_id"`
		VersionID uuid.UUID `json:"version_id"`
		Valid     bool      `json:"valid"`
		Actions   []Action  `json:"actions"`
	}
	if err = json.Unmarshal(applied.Result, &result); err != nil || !result.Valid || len(result.Actions) != 1 {
		t.Fatalf("%s %v", applied.Result, err)
	}
	for _, model := range []any{&bot.JourneyBinding{}, &bot.PublishedSnapshot{}, &bot.JourneyFlowDeployment{}} {
		var n int64
		s.db.Model(model).Count(&n)
		if n != 0 {
			t.Fatal("draft caused publication or binding")
		}
	}
	edit, err := s.prepare(ctx, a, sess, "draft_experience_edit", map[string]any{"journey_id": result.JourneyID.String(), "instruction": "change welcome message"})
	if err != nil {
		t.Fatal(err)
	}
	s.db.Model(&bot.BotVersion{}).Where("id = ?", result.VersionID).Update("updated_at", time.Now().Add(time.Second))
	_, err = s.applyMutation(ctx, s.db, a, edit)
	status(t, err, 409)
	s.db.Model(&bot.BotVersion{}).Where("id = ?", result.VersionID).Update("status", bot.VersionStatusPublished)
	_, err = s.prepare(ctx, a, sess, "draft_experience_edit", map[string]any{"journey_id": result.JourneyID.String(), "instruction": "change welcome"})
	status(t, err, 409)
}
func TestExperienceValidationRepairAndFlag(t *testing.T) {
	for _, repair := range []bool{true, false} {
		t.Run(map[bool]string{true: "repair", false: "flag"}[repair], func(t *testing.T) {
			s, a := experienceFixture(t)
			s.options.Mock = false
			d, _ := bot.JourneyTemplate("custom")
			bad := d
			bad.Steps = append([]bot.JourneyStep(nil), d.Steps...)
			bad.Steps[0].Kind = "invented_step"
			if experienceCheck(bad).Valid {
				t.Fatal("unknown step accepted")
			}
			second := bad
			if repair {
				second = d
			}
			f := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: string(encoded(bad))}}, {Message: provider.Message{Content: string(encoded(second))}}}}
			s.extractor = f
			_, v, err := s.generateExperience(context.Background(), a, d, "collect cake choices")
			if err != nil || v.Valid != repair || len(f.requests) != 2 {
				t.Fatalf("%+v %v", v, err)
			}
			var n int64
			s.db.Model(&Usage{}).Where("feature = ?", "experience_generation").Count(&n)
			if n != 2 {
				t.Fatal("rounds not budgeted")
			}
			s.db.Model(&bot.Bot{}).Count(&n)
			if n != 0 {
				t.Fatal("generation persisted journey")
			}
		})
	}
}
func TestExperienceMergeLimits(t *testing.T) {
	d, _ := bot.JourneyTemplate("custom")
	base := experienceDraft{Mode: d.Mode, Name: d.Name, Purpose: d.Purpose, EntryKeyword: d.Trigger, TemplateID: "custom", Graph: d, Steps: experienceOutline(d), Validation: experienceCheck(d)}
	merged, err := mergeEdits("experience_draft", encoded(base), encoded(map[string]any{"name": "New cake draft", "entry_keyword": "cake"}))
	if err != nil {
		t.Fatal(err)
	}
	var got experienceDraft
	json.Unmarshal(merged, &got)
	if got.Graph.Name != "New cake draft" || got.Graph.Trigger != "cake" {
		t.Fatal("edits lost")
	}
	injected := d
	injected.Steps = append([]bot.JourneyStep(nil), d.Steps...)
	injected.Steps[0].Text = "injected"
	if _, err = mergeEdits("experience_draft", encoded(base), encoded(map[string]any{"graph": injected})); err == nil {
		t.Fatal("graph injection accepted")
	}
	if _, err = mergeEdits("experience_draft", encoded(base), encoded(map[string]any{"steps": base.Steps[:1]})); err == nil {
		t.Fatal("required step removed")
	}
	for _, mode := range []string{"automated_commerce", "guided_questions", "whatsapp_flow", "ai"} {
		name, args := mockRoute("draft experience " + mode)
		if name != "draft_experience" || args["mode"] != mode {
			t.Fatal(name, args)
		}
	}
}

func TestExperienceModesAndCurrentDraftEdit(t *testing.T) {
	s, a := experienceFixture(t)
	ctx := context.Background()
	sess, _ := s.CreateSession(ctx, a, "flow_studio", "/journeys")
	for _, mode := range []string{"automated_commerce", "guided_questions", "whatsapp_flow", "ai"} {
		args := experienceArgs()
		args["mode"] = mode
		delete(args, "template_id")
		p, err := s.prepare(ctx, a, sess, "draft_experience", args)
		if err != nil {
			t.Fatal(err)
		}
		var d experienceDraft
		json.Unmarshal(p.Payload, &d)
		if !d.Validation.Valid {
			t.Fatalf("%s: %+v", mode, d.Validation)
		}
	}
	turn, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "draft guided_questions experience"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Proposal == nil {
		t.Fatal("no proposal")
	}
	applied, err := s.Decide(ctx, a, turn.Proposal.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		JourneyID uuid.UUID `json:"journey_id"`
	}
	json.Unmarshal(applied.Result, &result)
	href := "/journeys/" + result.JourneyID.String()
	turn, err = s.Chat(ctx, a, sess.ID, MessageInput{Text: "change welcome message", Page: href})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Proposal == nil || turn.Proposal.Kind != "experience_edit" {
		t.Fatal("missing edit")
	}
	var edit experienceEdit
	json.Unmarshal(turn.Proposal.Payload, &edit)
	if len(edit.Changes) != 1 || edit.Changes[0] != "Updated step: Updated welcome" {
		t.Fatal(edit.Changes)
	}
	if _, err = s.Decide(ctx, a, turn.Proposal.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"publish it", "activate this", "bind a number", "upload it", "change channel default"} {
		turn, err = s.Chat(ctx, a, sess.ID, MessageInput{Text: text, Page: href})
		if err != nil {
			t.Fatal(err)
		}
		if turn.Proposal != nil || !strings.Contains(turn.Messages[1].Content, "can't") {
			t.Fatal("unsafe action")
		}
		var actions []Action
		json.Unmarshal(turn.Messages[1].Actions, &actions)
		if len(actions) != 1 || actions[0].Href != href {
			t.Fatal(actions)
		}
	}
	for _, name := range []string{"list_experiences", "list_journey_templates"} {
		if _, err = s.runRead(ctx, a, name, nil); err != nil {
			t.Fatal(err)
		}
	}
}
func TestExperienceHTTPContract(t *testing.T) {
	s, a := experienceFixture(t)
	app := fiber.New(fiber.Config{ErrorHandler: httperror.Handler})
	app.Use(func(c *fiber.Ctx) error { auth.SetCurrentUser(c, a); return c.Next() })
	NewHandler(s).Register(app.Group("/v1"))
	call := func(path string, body any) []byte {
		t.Helper()
		req := httptest.NewRequest("POST", path, bytes.NewReader(encoded(body)))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("%d %s", res.StatusCode, raw)
		}
		return raw
	}
	var sess struct{ Data Session }
	json.Unmarshal(call("/v1/assistant/sessions", map[string]any{"surface": "flow_studio", "page": "/journeys"}), &sess)
	var turn struct{ Data Turn }
	json.Unmarshal(call("/v1/assistant/sessions/"+sess.Data.ID.String()+"/messages", map[string]any{"text": "Draft a guided_questions experience for cake"}), &turn)
	if turn.Data.Proposal == nil || turn.Data.Proposal.Kind != "experience_draft" {
		t.Fatal("proposal contract")
	}
	var applied struct {
		Data struct {
			Proposal Proposal `json:"proposal"`
			Result   struct {
				EditorHref string   `json:"editor_href"`
				Actions    []Action `json:"actions"`
				Valid      bool     `json:"valid"`
			} `json:"result"`
		}
	}
	json.Unmarshal(call("/v1/assistant/proposals/"+turn.Data.Proposal.ID.String()+"/apply", map[string]any{}), &applied)
	if applied.Data.Proposal.Status != "applied" || !applied.Data.Result.Valid || len(applied.Data.Result.Actions) != 1 || !allowedExperienceHref(applied.Data.Result.EditorHref) {
		t.Fatal("apply contract")
	}
}
func TestExperienceMalformedFlagAndOptionalRemoval(t *testing.T) {
	s, a := experienceFixture(t)
	s.options.Mock = false
	f := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: `{"evil":"field"}`}}, {Message: provider.Message{Content: `not JSON`}}}}
	s.extractor = f
	p, err := s.prepare(context.Background(), a, Session{}, "draft_experience", experienceArgs())
	if err != nil {
		t.Fatal(err)
	}
	var d experienceDraft
	json.Unmarshal(p.Payload, &d)
	if d.Validation.Valid || len(d.Validation.Errors) == 0 {
		t.Fatal("malformed output lost errors")
	}
	graph, _ := bot.JourneyTemplate("custom")
	graph.Steps = append(graph.Steps, bot.JourneyStep{Key: "optional", Kind: "message", Title: "Optional", Next: "question"})
	graph.Steps[0].Next = "optional"
	base := experienceDraft{Graph: graph, Steps: experienceOutline(graph)}
	steps := base.Steps[:len(base.Steps)-1]
	merged, err := mergeEdits("experience_draft", encoded(base), encoded(map[string]any{"steps": steps}))
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(merged, &d)
	if len(d.Graph.Steps) != len(graph.Steps)-1 {
		t.Fatal("optional removal failed")
	}
	if d.Validation.Valid {
		t.Fatal("missing route should be flagged")
	}
}

func TestExperienceConnectionDraftOnlyAndFlowCompiler(t *testing.T) {
	s, a := experienceFixture(t)
	ctx := context.Background()
	connection := core.Channel{ID: uuid.New(), OrganizationID: a.OrganizationID, Provider: "whatsapp", Status: "connected", Config: `{"default_journey_id":"33333333-3333-4333-8333-333333333333"}`}
	if err := s.db.Create(&connection).Error; err != nil {
		t.Fatal(err)
	}
	args := experienceArgs()
	args["connection_id"] = connection.ID.String()
	p, err := s.prepare(ctx, a, sessionFor(t, s, a), "draft_experience", args)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.applyMutation(ctx, s.db, a, p); err != nil {
		t.Fatal(err)
	}
	var got core.Channel
	s.db.First(&got, "id = ?", connection.ID)
	if got.Config != connection.Config {
		t.Fatal("channel default changed")
	}
	var n int64
	s.db.Model(&bot.JourneyBinding{}).Count(&n)
	if n != 0 {
		t.Fatal("connection bound")
	}
	connection.Provider = "test"
	s.db.Save(&connection)
	_, err = s.prepare(ctx, a, Session{}, "draft_experience", args)
	status(t, err, 400)
	connection.Provider = "whatsapp"
	connection.OrganizationID = uuid.New()
	s.db.Save(&connection)
	_, err = s.prepare(ctx, a, Session{}, "draft_experience", args)
	status(t, err, 400)
	blank, _ := bot.JourneyTemplate("blank")
	blank.Mode = "whatsapp_flow"
	v := experienceCheck(blank)
	if v.Valid || len(v.Errors) == 0 {
		t.Fatal("compiler errors missing")
	}
	order, _ := bot.JourneyTemplate("order")
	order.Mode = "whatsapp_flow"
	if len(experienceCheck(order).Warnings) == 0 {
		t.Fatal("compiler warnings missing")
	}
}

func TestExperienceNameFrom(t *testing.T) {
	if got := experienceNameFrom(`when someone sends "cake", ask what size of cake they want`); got != `When someone sends "cake", ask what` {
		t.Fatalf("got %q", got)
	}
	if experienceNameFrom("  ") != "" {
		t.Fatal("blank description should give blank name")
	}
}
