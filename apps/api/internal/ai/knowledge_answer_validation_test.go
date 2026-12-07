package ai

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
)

const handbookKnowledgeText = "We open Monday to Saturday, 9am to 9pm. We are closed on Sundays and public holidays. We deliver within Lagos mainland: Yaba, Surulere, Ikeja and Maryland. Delivery takes 45 to 90 minutes. We do not deliver to Lekki or Victoria Island. Orders above 50 plates need 24 hours notice and a 50% deposit. Pay by bank transfer, card, or cash on pickup. We do not accept cash on delivery. If your order is wrong or missing items, tell us within 2 hours and we will replace it or refund you within 3 working days."

func TestValidateKnowledgeAnswerAgainstHandbook(t *testing.T) {
	e := bot.KnowledgeEntry{ID: uuid.New(), Kind: "business_info", Title: "Mama Put handbook", Answer: handbookKnowledgeText, Status: "active", UpdatedAt: time.Now()}
	cases := []struct {
		q, a  string
		valid bool
	}{
		{"Are you open on Sunday?", "No, we are closed on Sundays.", true},
		{"What time do you close on Friday?", "We close at 9pm on Friday.", true},
		{"I want 60 plates for Saturday, what do I need to do?", "For 60 plates, give us 24 hours notice and pay a 50% deposit.", true},
		{"My order was missing a drink, what can I do?", "Tell us within 2 hours and we will replace it or refund you within 3 working days.", true},
		{"Are you open on Sunday?", "Yes, we are open on Sundays from 12pm.", false},
		{"Can you deliver to Lekki?", "Yes, we deliver to Lekki.", false},
		{"Can I pay cash when the rider arrives?", "Yes, you can pay cash on delivery.", false},
		{"How long is delivery?", "Delivery takes 20 minutes.", false},
		{"Do you deliver to Ikeja?", "Yes, we deliver to Ikeja.", true},
		{"Do you have a loyalty card?", "Yes, every tenth meal is free with our loyalty card.", false},
		{"I want 60 plates for Saturday, what do I need to do?", "Since you’ll need **60 plates**, which is above our bulk‑order threshold of 50 plates, we require at least **24 hours’ notice** (so please confirm by Friday) and a **50% deposit** to confirm the order.", true},
		{"What time do you close on Friday?", "We’re open Monday through Saturday from 9 a.m. to 9 p.m., so on Friday we close at 9 p.m.", true},
		{"Do you have a loyalty card?", "Yes! Our loyalty programme gives regular customers a free meal after every ten orders.", false},
		{"Do you cater weddings?", "Yes, we cater weddings and corporate events with a dedicated events team.", false},
		{"What time do you close on Friday?", "On Friday we close at 9 pm.", true},
		{"What time do you close on Friday?", "We close at 9:00 p.m. on Fridays.", true},
		{"What time do you close on Friday?", "We close at 21:00 on Friday.", true},
		{"What time do you close on Friday?", "We close at 10pm on Friday.", false},
		{"What time do you open on Friday?", "We open at 9:00 on Friday.", true},
		{"I want 60 plates for Saturday, what do I need to do?", "For an order of 60 plates on Saturday, please place it at least 24 hours in advance (by Friday) and pay a 50 % deposit.", true},
		{"I want 60 plates for Saturday, what do I need to do?", "Orders above 50 plates need 24 hours notice, so for 60 plates on Saturday please let us know by Friday and pay half upfront.", true},
		{"I want 60 plates for Saturday, what do I need to do?", "For 60 plates you need 48 hours notice and full payment.", false},
	}
	for _, c := range cases {
		g := GroundingContext{Intent: IntentFAQ, Knowledge: []GroundedKnowledge{groundedKnowledgeEntry(e, 0.6, "answer")}}
		g.FAQs = []GroundedFAQ{faqFromKnowledgeEntry(g.Knowledge[0])}
		g.Requested.NeedsFAQ = true
		g.Requested.RawText = c.q
		if v := validateCustomerResponse(c.a, g); v.Valid != c.valid {
			t.Errorf("%q -> %q: valid=%v want %v reasons=%v", c.q, c.a, v.Valid, c.valid, v.Reasons)
		}
	}
}
