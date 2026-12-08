package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"strings"
	"testing"
)

func TestJourneyFlowPolishedAndLegacyData(t *testing.T) {
	step := bot.JourneyStep{Key: "choice", Title: "Choose an item", Text: "Which item would you like?", Source: "variants"}
	config := bot.VersionConfiguration{Steps: []bot.Step{{StepKey: step.Key, Metadata: jsonValue(map[string]any{"journey": step})}}}
	session := ConversationSession{Status: SessionActive, CurrentStepKey: step.Key, SystemContext: jsonValue(map[string]any{"journey_turn": "synthetic-turn", "journey_options": []map[string]any{{"id": "one", "label": "Blue - NGN 2,500.00", "flow_title": "Blue", "description": "NGN 2,500.00"}, {"id": "two", "label": "Other"}}})}
	question := OutboundMessage{Text: step.Text, Metadata: map[string]any{"step": step.Key}}
	result := RuntimeResult{Messages: []OutboundMessage{{Text: "Choose a current option"}, question}, Metadata: map[string]any{"journey_validation_error": "Choose a current option"}}
	data := journeyFlowResponse(config, session, result, true)["data"].(map[string]any)
	if data["has_error"] != true || data["error"] != "Choose a current option" || data["prompt"] != step.Text {
		t.Fatalf("validation presentation: %+v", data)
	}
	options := data["options"].([]map[string]string)
	if options[0]["title"] != "Blue" || options[0]["description"] != "NGN 2,500.00" {
		t.Fatalf("genuine catalogue information missing: %+v", options)
	}
	if _, ok := options[1]["description"]; ok {
		t.Fatal("invented description")
	}
	data = journeyFlowResponse(config, session, RuntimeResult{Messages: []OutboundMessage{question}}, true)["data"].(map[string]any)
	if data["has_error"] != false || data["error"] == "" {
		t.Fatalf("hidden error must bind boolean and nonblank text: %+v", data)
	}
	legacy := journeyFlowResponse(config, session, result, false)["data"].(map[string]any)
	if len(legacy) != 4 || legacy["error"] != "" || legacy["prompt"] != "Choose a current option\n\n"+step.Text {
		t.Fatalf("legacy contract changed: %+v", legacy)
	}
	legacyOptions := legacy["options"].([]map[string]string)
	if len(legacyOptions[0]) != 2 || legacyOptions[0]["title"] != "Blue - NGN 2,500.00" {
		t.Fatalf("legacy options changed: %+v", legacyOptions)
	}
	fallback := question
	fallback.Text += "\n1. Blue - NGN 2,500.00"
	data = journeyFlowResponse(config, session, RuntimeResult{Messages: []OutboundMessage{fallback}}, true)["data"].(map[string]any)
	if data["prompt"] != step.Text {
		t.Fatalf("chat option fallback leaked into native question: %+v", data)
	}
	session.Status = SessionCompleted
	finish := journeyFlowResponse(config, session, RuntimeResult{Messages: []OutboundMessage{{Text: "Order SYNTH-123 received."}}}, true)
	if finish["screen"] != "FINISH" || finish["data"].(map[string]any)["prompt"] != "Order SYNTH-123 received." {
		t.Fatalf("confirmation lost reference: %+v", finish)
	}
	longSummary := strings.Repeat("Synthetic summary ", 400) + "Order SYNTH-TAIL received."
	bounded := journeyFlowResponse(config, session, RuntimeResult{Messages: []OutboundMessage{{Text: longSummary}}}, true)["data"].(map[string]any)["prompt"].(string)
	if len([]rune(bounded)) != 4096 || !strings.HasSuffix(bounded, "Order SYNTH-TAIL received.") {
		t.Fatal("confirmation must fit Meta text limit and retain final reference")
	}
	unbounded := journeyFlowResponse(config, session, RuntimeResult{Messages: []OutboundMessage{{Text: longSummary}}}, false)["data"].(map[string]any)["prompt"]
	if unbounded != longSummary {
		t.Fatal("legacy summary changed")
	}

}

func TestJourneyFlowDeployedSchemaDetection(t *testing.T) {
	fx, detail := journeyFixture(t, "support")
	config, err := bot.NewService(fx.db).GetConfiguration(context.Background(), fx.actor, detail.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(bot.CompileJourneyFlow(bot.JourneyFromConfiguration(config)).JSON)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(raw)
	deployedHash := hex.EncodeToString(hash[:])
	if !journeyFlowHashMatches(config, deployedHash) || journeyFlowHashMatches(config, "") || journeyFlowHashMatches(config, "historical-schema-hash") {
		t.Fatal("schema hash detection failed")
	}
	session := ConversationSession{OrganizationID: fx.actor.OrganizationID, BotVersionID: detail.Version.ID, ChannelID: fx.channel.ID}
	if ok, err := fx.service.journeyFlowUsesPolishedSchema(context.Background(), config, session); err != nil || ok {
		t.Fatalf("unknown deployment should retain legacy schema: %v %v", ok, err)
	}
	row := bot.JourneyFlowDeployment{ID: uuid.New(), OrganizationID: session.OrganizationID, VersionID: session.BotVersionID, ConnectionID: session.ChannelID, Status: "published", CompiledHash: deployedHash}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := fx.service.journeyFlowUsesPolishedSchema(context.Background(), config, session); err != nil || !ok {
		t.Fatalf("published schema not detected: %v %v", ok, err)
	}
	fx.db.Model(&row).Update("compiled_hash", "historical-schema-hash")
	if ok, err := fx.service.journeyFlowUsesPolishedSchema(context.Background(), config, session); err != nil || ok {
		t.Fatalf("historical deployment should retain legacy schema: %v %v", ok, err)
	}
}

func TestJourneyFlowPreviewInvalidAnswerUsesEndpointData(t *testing.T) {
	fx, detail := journeyFixture(t, "order")
	seedCommerce(t, fx)
	preview, err := fx.service.StartJourneyPreview(context.Background(), fx.actor, detail.Version.ID, "normal")
	if err != nil {
		t.Fatal(err)
	}
	if preview.FlowData["has_error"] != false {
		t.Fatal("initial preview should hide error")
	}
	preview = journeyPreviewAnswer(t, fx, preview, "not-a-current-option")
	if preview.FlowData["has_error"] != true || preview.FlowData["error"] == "" {
		t.Fatalf("invalid choice lacks bound error: %+v", preview.FlowData)
	}
	if strings.Contains(stringValue(preview.FlowData["prompt"]), stringValue(preview.FlowData["error"])) {
		t.Fatal("validation error duplicated into prompt")
	}
}
