package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
)

func TestMerchantKnowledgeWithoutQuestions(t *testing.T) {
	cases := []struct{ query, answer, title string }{
		{"Do you open on Sundays?", "We are closed on Sundays.", "Operating Hours"},
		{"how much notice do you need for 60 plates?", "Bulk orders above 50 plates need 24 hours notice.", "Bulk Order Policy"},
		{"Do you have vegetarian meals?", "Yes, ask for the vegetable stew.", "FAQ"},
		{"What is your return policy for drinks?", "Drinks can be returned unopened within 24 hours.", "Return policy"},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			chat := &staticRegressionProvider{response: tc.answer}
			f := newAIRegressionFixture(t, chat)
			// Exclude seeded knowledge so these match the sparse staging records.
			f.db.Where("organization_id = ?", f.orgA.orgID).Delete(&bot.FAQ{})
			records := []struct{ kind, title, answer string }{
				{"business_info", "Opening Hours", "We open Monday to Saturday 9am to 9pm."},
				{"business_info", "Operating Hours", "We are closed on Sundays."},
				{"business_info", "Bulk Order Policy", "Bulk orders above 50 plates need 24 hours notice."},
				{"faq", "FAQ", "Do you have vegetarian meals? Yes, ask for the vegetable stew."},
				{"returns", "Return policy", "Drinks can be returned unopened within 24 hours."},
				{"returns", "terms", "Terms and Conditions\nOrders are confirmed after payment."},
				{"policy", "Review me", "Pickup is at 5 Adeniran Ogunsanya St."},
			}
			for _, r := range records {
				seedMerchantKnowledgeWithStatus(t, f, f.orgA, r.kind, "", r.title, "", r.answer, nil, "active")
			}
			result := retrieveKnowledgeForTest(t, f, f.orgA.orgID, tc.query)
			found := false
			openingFound := false
			for _, entry := range result.Entries {
				if entry.Title == "Opening Hours" {
					openingFound = true
				}
				if entry.Title == tc.title {
					found = true
				}
				if tc.title == "Return policy" && entry.Title != tc.title {
					t.Fatalf("unrelated return context: %+v", result)
				}
			}
			if tc.title == "Operating Hours" && !openingFound {
				t.Fatalf("missing complementary hours: %+v", result)
			}
			if !found || len(result.Unknown) > 0 {
				t.Fatalf("missing evidence: %+v", result)
			}
			g := GroundingContext{Intent: IntentFAQ, Requested: RequestedFacts{RawText: tc.query, NeedsFAQ: true}, Knowledge: result.Entries, FAQs: result.Matches}
			if canAnswerDeterministically(g) {
				t.Fatal("expected model composition")
			}
			answer, validation, err := f.service.generateValidatedAnswer(context.Background(), []provider.Message{{Role: "user", Content: tc.query}}, g)
			if err != nil || !validation.Valid || answer != tc.answer || len(chat.requests) != 1 {
				t.Fatalf("composition failed: %q %+v %v", answer, validation, err)
			}
			contextText := chat.requests[0].Messages[1].Content
			if !strings.Contains(contextText, tc.title) {
				t.Fatal("model missing evidence")
			}
			chat.requests = nil
			sessionID := f.startSession(t, f.orgA)
			reply := f.send(t, f.orgA, sessionID, tc.query)
			if reply.Message.Body != tc.answer || len(chat.requests) != 1 {
				_, _, plan, ground := phaseCBuildGrounding(t, f, f.orgA, sessionID, tc.query)
				t.Fatalf("full path failed: %q calls=%d plan=%+v ground=%+v", reply.Message.Body, len(chat.requests), plan, ground)
			}
			unrelated := retrieveKnowledgeForTest(t, f, f.orgA.orgID, "do you sell laptops")
			unrelatedReply := f.send(t, f.orgA, f.startSession(t, f.orgA), "do you sell laptops")
			if !meansGroundedUnknownAnswer(unrelatedReply.Message.Body) {
				t.Fatalf("unrelated reply: %q", unrelatedReply.Message.Body)
			}
			if len(unrelated.Entries) > 0 {
				t.Fatalf("unrelated evidence: %+v", unrelated)
			}
		})
	}
}

func TestKnowledgeValidationInferenceAndInventions(t *testing.T) {
	g := GroundingContext{Intent: IntentFAQ, Requested: RequestedFacts{RawText: "Do you open on Sundays?", NeedsFAQ: true}, Knowledge: []GroundedKnowledge{{Answer: "We open Monday to Saturday 9am to 9pm."}}, FAQs: []GroundedFAQ{{Answer: "We open Monday to Saturday 9am to 9pm."}}}
	if v := validateCustomerResponse("We are closed on Sunday.", g); !v.Valid {
		t.Fatalf("inference rejected: %+v", v)
	}
	g.Knowledge[0].Answer = "Drinks can be returned unopened within 24 hours."
	g.FAQs[0].Answer = g.Knowledge[0].Answer
	for _, answer := range []string{"Drinks can be returned unopened within 48 hours.", "Drinks can be returned opened within 24 hours.", "Drinks can be returned unopened within 24 hours for NGN 500."} {
		if v := validateCustomerResponse(answer, g); v.Valid {
			t.Fatalf("invented fact accepted: %q", answer)
		}
	}
}

func TestPossiblyRelevantKnowledgeAllowsModelUnknown(t *testing.T) {
	chat := &staticRegressionProvider{response: "I do not have that information from this merchant yet."}
	f := newAIRegressionFixture(t, chat)
	f.db.Where("organization_id = ?", f.orgA.orgID).Delete(&bot.FAQ{})
	seedMerchantKnowledgeWithStatus(t, f, f.orgA, "faq", "", "Notes", "", "Please allow advance planning for bulk requests.", nil, "active")
	query := "planning for catering tomorrow"
	result := retrieveKnowledgeForTest(t, f, f.orgA.orgID, query)
	if len(result.Entries) != 1 || len(result.Unknown) != 0 || !strings.Contains(result.Entries[0].MatchedOn, "possibly_relevant") {
		t.Fatalf("expected tentative context: %+v", result)
	}
	g := GroundingContext{Intent: IntentFAQ, Requested: RequestedFacts{RawText: query, NeedsFAQ: true}, Knowledge: result.Entries, FAQs: result.Matches}
	if canAnswerDeterministically(g) || !strings.Contains(g.PromptContext(), "Possibly relevant merchant knowledge") {
		t.Fatal("tentative knowledge must reach model with qualification")
	}
	_, v, err := f.service.generateValidatedAnswer(context.Background(), nil, g)
	if err != nil || !v.Valid {
		t.Fatalf("model refusal rejected: %+v %v", v, err)
	}
}
