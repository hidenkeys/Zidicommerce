package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"regexp"
	"strings"
	"testing"
)

func TestJourneyCanonicalMappingValidationAcceptsPostgresJSONButRejectsTampering(t *testing.T) {
	fx := newBotFixture(t)
	if err := fx.db.AutoMigrate(&JourneyBinding{}, &JourneyFlowDeployment{}); err != nil {
		t.Fatal(err)
	}
	detail, err := fx.service.CreateJourney(context.Background(), fx.actor, "order", "Mapping validation")
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.service.ensureEditable(context.Background(), fx.actor, detail.Version.ID); err == nil {
		t.Fatal("generic graph edits could bypass the journey version lock")
	}
	config, err := fx.service.loadConfiguration(context.Background(), fx.actor.OrganizationID, detail.Version)
	if err != nil {
		t.Fatal(err)
	}
	for i := range config.Actions {
		var inputs any
		if err := json.Unmarshal([]byte(config.Actions[i].InputMappings), &inputs); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.MarshalIndent(inputs, "", "  ")
		config.Actions[i].InputMappings = string(raw)
	}
	if result := validateConfiguration(config); !result.Valid {
		t.Fatalf("JSON formatting must not block publication: %+v", result.Issues)
	}
	original := config.Actions[0].OutputMappings
	config.Actions[0].OutputMappings = `{"order_id":"variables.payment_status"}`
	if validateConfiguration(config).Valid {
		t.Fatal("altered output mappings accepted")
	}
	config.Actions[0].OutputMappings = original
	for i := range config.Steps {
		if config.Steps[i].ActionID != nil {
			config.Steps[i].ActionID = nil
			break
		}
	}
	if validateConfiguration(config).Valid {
		t.Fatal("removed mandatory action accepted")
	}
}

func TestJourneyTemplatesAndCompiler(t *testing.T) {
	for _, template := range JourneyTemplates() {
		t.Run(template["id"], func(t *testing.T) {
			d, _ := JourneyTemplate(template["id"])
			if v := ValidateJourney(d); !v.Valid {
				t.Fatalf("invalid template: %+v", v.Issues)
			}
			c := CompileJourneyFlow(d)
			if template["id"] == "blank" {
				if len(c.Errors) != 1 || c.Errors[0].Message != "A Flow needs at least one customer input screen" {
					t.Fatalf("blank native Flow needs input: %+v", c.Errors)
				}
				return
			}
			if template["id"] == "entry_menu" {
				if len(c.Errors) == 0 {
					t.Fatal("cross-journey menu must explicitly use guided chat")
				}
				return
			}
			if len(c.Errors) > 0 {
				t.Fatalf("flow: %+v", c.Errors)
			}
			c2 := CompileJourneyFlow(d)
			if jsonValue(c.JSON) != jsonValue(c2.JSON) {
				t.Fatal("unstable compiler")
			}
			routes := c.JSON["routing_model"].(map[string][]string)
			visiting, done := map[string]bool{}, map[string]bool{}
			var visit func(string)
			visit = func(id string) {
				if visiting[id] {
					t.Fatalf("cyclic provider routing model: %s", id)
				}
				if done[id] {
					return
				}
				visiting[id] = true
				for _, target := range routes[id] {
					if target == id {
						t.Fatal("provider self route")
					}
					visit(target)
				}
				visiting[id], done[id] = false, true
			}
			for id := range routes {
				if strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_") != "" {
					t.Fatalf("invalid provider screen id: %s", id)
				}
				visit(id)
			}
		})
	}
}

func TestJourneyCRUDScopeImmutableAndRollback(t *testing.T) {
	fx := newBotFixture(t)
	ctx := context.Background()
	if err := fx.db.AutoMigrate(&JourneyBinding{}, &JourneyFlowDeployment{}); err != nil {
		t.Fatal(err)
	}
	d, _ := JourneyTemplate("order")
	detail, err := fx.service.CreateJourney(ctx, fx.actor, "order", d.Name)
	if err != nil {
		t.Fatal(err)
	}
	other := auth.CurrentUser{ID: uuid.New(), OrganizationID: uuid.New(), Role: authz.MerchantAdmin}
	if _, err := fx.service.GetJourney(ctx, other, detail.Bot.ID, nil); err == nil {
		t.Fatal("cross tenant read")
	}
	viewer := fx.actor
	viewer.Role = authz.Viewer
	if _, err := fx.service.SaveJourney(ctx, viewer, detail.Version.ID, d); err == nil {
		t.Fatal("viewer edit")
	}
	published, err := fx.service.PublishJourney(ctx, fx.actor, detail.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.service.SaveJourney(ctx, fx.actor, published.Version.ID, d); err == nil {
		t.Fatal("published edit")
	}
	clone, err := fx.service.CloneJourneyDraft(ctx, fx.actor, detail.Bot.ID, published.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if clone.Version.Status != VersionStatusDraft || len(clone.Definition.Steps) != len(d.Steps) {
		t.Fatal("bad clone")
	}
	if _, err := fx.service.ActivateJourney(ctx, fx.actor, detail.Bot.ID, published.Version.ID, "guided_chat", true); err != nil {
		t.Fatal(err)
	}
}

func TestJourneySafetyValidation(t *testing.T) {
	d, _ := JourneyTemplate("order")
	for i := range d.Steps {
		if d.Steps[i].Kind == "check_inventory" {
			d.Steps[i].Kind = "message"
		}
	}
	if ValidateJourney(d).Valid {
		t.Fatal("inventory bypass")
	}
	d, _ = JourneyTemplate("order")
	for i := range d.Steps {
		if d.Steps[i].Kind == "create_order" {
			d.Steps[i].VisibleWhen = "optional"
		}
	}
	if ValidateJourney(d).Valid {
		t.Fatal("skipping mandatory order boundary")
	}
	d, _ = JourneyTemplate("order")
	d.Steps[0].Text = "<script>alert(1)</script>"
	if ValidateJourney(d).Valid {
		t.Fatal("markup accepted")
	}
}

func TestJourneyRejectsUnknownStepType(t *testing.T) {
	d, _ := JourneyTemplate("custom")
	d.Steps[0].Kind = "invented_action"
	result := ValidateJourney(d)
	if result.Valid {
		t.Fatal("unknown step kind must not pass the server validator")
	}
	found := false
	for _, issue := range result.Issues {
		if issue.Path == "steps.welcome" && issue.Message == "Unknown step type" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing typed validator error: %+v", result.Issues)
	}
}

// This synthetic fixture covers each native selection shape without tenant data.
func polishedFlowFixture() JourneyDefinition {
	return JourneyDefinition{Name: "Synthetic request", Purpose: "request", Category: "custom", TTLMinutes: 60, Trigger: "request", Mode: "whatsapp_flow", Start: "name", Steps: []JourneyStep{
		{Key: "name", Kind: "question", Title: "Your name", Text: "What name should we use?", AnswerType: "text", Required: true, Next: "delivery"},
		{Key: "delivery", Kind: "question", Title: "Delivery", Text: "How would you like to receive it?", AnswerType: "single_choice", Options: []JourneyOption{{ID: "pickup", Label: "Collect", Value: "pickup"}, {ID: "delivery", Label: "Delivery", Value: "delivery"}}, Next: "catalogue"},
		{Key: "catalogue", Kind: "question", Title: "Choose an item", Text: "Choose an item from our catalogue.", Source: "variants", Next: "confirm", Failure: "end"},
		{Key: "confirm", Kind: "question", Title: "Confirmation", Text: "Shall we send your request?", AnswerType: "yes_no", Next: "end"},
		{Key: "end", Kind: "end", Title: "Received", Text: "Your request has been received."},
	}}
}

func TestJourneyFlowPolishedLayout(t *testing.T) {
	d := polishedFlowFixture()
	c := CompileJourneyFlow(d)
	if len(c.Errors) > 0 {
		t.Fatalf("synthetic fixture invalid: %+v", c.Errors)
	}
	screens := c.JSON["screens"].([]map[string]any)
	for i, screen := range screens {
		children := screen["layout"].(map[string]any)["children"].([]map[string]any)
		if screen["id"] == "FINISH" {
			if len(children) != 4 || children[0]["type"] != "TextHeading" || children[2]["type"] != "TextCaption" || children[3]["label"] != "Done" {
				t.Fatalf("confirmation layout: %+v", children)
			}
			if children[3]["on-click-action"].(map[string]any)["name"] != "complete" {
				t.Fatal("completion action changed")
			}
			continue
		}
		children = children[0]["children"].([]map[string]any)
		if children[0]["type"] != "TextSubheading" || children[1]["markdown"] != true {
			t.Fatal("missing prompt hierarchy")
		}
		if children[2]["visible"] != "${data.has_error}" || children[2]["font-weight"] != "bold" {
			t.Fatal("error must be conditionally visible and bold")
		}
		expected := []string{"TextInput", "RadioButtonsGroup", "Dropdown", "RadioButtonsGroup"}[i]
		if children[3]["type"] != expected {
			t.Fatalf("picker %d: %+v", i, children[3])
		}
		footer := children[len(children)-1]
		label := "Next"
		if i == 3 {
			label = "Submit"
		}
		if footer["label"] != label {
			t.Fatalf("footer: %+v", footer)
		}
		payload := footer["on-click-action"].(map[string]any)["payload"].(map[string]any)
		if len(payload) != 2 || payload["answer"] != "${form.answer}" || payload["turn"] != "${data.turn}" {
			t.Fatal("exchange payload changed")
		}
		if screen["refresh_on_back"] != true {
			t.Fatal("back refresh changed")
		}
	}
}

func TestJourneyFlowEveryDataBindingDeclared(t *testing.T) {
	definitions := []JourneyDefinition{polishedFlowFixture()}
	for _, template := range JourneyTemplates() {
		d, _ := JourneyTemplate(template["id"])
		definitions = append(definitions, d)
	}
	binding := regexp.MustCompile(`\$\{data\.([A-Za-z_][A-Za-z0-9_]*)[^}]*\}`)
	for _, d := range definitions {
		compiled := CompileJourneyFlow(d)
		for _, screen := range compiled.JSON["screens"].([]map[string]any) {
			data := screen["data"].(map[string]any)
			raw, _ := json.Marshal(screen["layout"])
			for _, match := range binding.FindAllStringSubmatch(string(raw), -1) {
				declaration, ok := data[match[1]].(map[string]any)
				if !ok || declaration["type"] == nil || declaration["__example__"] == nil {
					t.Fatalf("%s/%s undeclared or incomplete %s", d.Name, screen["id"], match[1])
				}
				if match[1] == "has_error" && declaration["type"] != "boolean" {
					t.Fatal("visible requires a boolean")
				}
			}
		}
	}
}

func TestJourneyFlowLongTextAndChoiceLimits(t *testing.T) {
	d := polishedFlowFixture()
	d.Steps[0].Text = strings.Repeat("Full question. ", 40)
	d.Steps[0].Help = "A real hint"
	d.Steps[1].Options = make([]JourneyOption, 7)
	for i := range d.Steps[1].Options {
		d.Steps[1].Options[i] = JourneyOption{ID: "option_" + fmt.Sprint(i), Label: fmt.Sprint(i), Value: fmt.Sprint(i)}
	}
	c := CompileJourneyFlow(d)
	screens := c.JSON["screens"].([]map[string]any)
	first := screens[0]["layout"].(map[string]any)["children"].([]map[string]any)[0]["children"].([]map[string]any)
	if first[1]["text"] != "${data.prompt}" || first[3]["type"] != "TextCaption" {
		t.Fatal("full prompt/help lost")
	}
	second := screens[1]["layout"].(map[string]any)["children"].([]map[string]any)[0]["children"].([]map[string]any)
	if second[3]["type"] != "Dropdown" {
		t.Fatal("long static list should use dropdown")
	}
	d.Steps[0].Text = strings.Repeat("x", 4097)
	d.Steps[0].Help = strings.Repeat("x", 410)
	c = CompileJourneyFlow(d)
	messages := jsonValue(c.Errors)
	if !strings.Contains(messages, "4096") || !strings.Contains(messages, "409 characters") {
		t.Fatal("native text limits not validated")
	}
}

func TestJourneyFlowScreenBudgetIncludesConfirmation(t *testing.T) {
	d := polishedFlowFixture()
	d.Steps = nil
	for i := 0; i < 29; i++ {
		key := fmt.Sprintf("question_%d", i)
		next := fmt.Sprintf("question_%d", i+1)
		if i == 28 {
			next = "end"
		}
		d.Steps = append(d.Steps, JourneyStep{Key: key, Kind: "question", Title: "Question", Text: "A synthetic question", Next: next})
	}
	d.Start = "question_0"
	d.Steps = append(d.Steps, JourneyStep{Key: "end", Kind: "end", Title: "Received", Text: "Request received"})
	c := CompileJourneyFlow(d)
	if len(c.Errors) != 0 || len(c.JSON["screens"].([]map[string]any)) != 30 {
		t.Fatalf("30-screen budget: %+v", c.Errors)
	}
	d.Steps = append(d.Steps, JourneyStep{Key: "extra", Kind: "question", Title: "Extra", Text: "Another synthetic question", Next: "end"})
	c = CompileJourneyFlow(d)
	if !strings.Contains(jsonValue(c.Errors), "fewer than 30 customer screens") {
		t.Fatal("confirmation must count toward screen budget")
	}
}
