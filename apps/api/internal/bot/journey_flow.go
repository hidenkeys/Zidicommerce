package bot

import (
	"crypto/sha256"

	"fmt"
	"strings"
)

type FlowCompilation struct {
	JSON     map[string]any    `json:"json"`
	Errors   []ValidationIssue `json:"errors"`
	Warnings []ValidationIssue `json:"warnings"`
}

func FlowScreenID(key string) string {
	sum := sha256.Sum256([]byte(key))
	// Meta accepts letters and underscores in screen IDs. Encode the same
	// 48-bit digest with A–P nibbles so IDs are stable across compilations.
	var id strings.Builder
	id.WriteString("S_")
	for _, b := range sum[:6] {
		id.WriteByte('A' + b>>4)
		id.WriteByte('A' + (b & 15))
	}
	return id.String()
}

// Commerce actions and conditions execute on the data endpoint, never in the
// device. Every rendered screen exchanges one answer with the same interpreter.
func CompileJourneyFlow(d JourneyDefinition) FlowCompilation {
	r := FlowCompilation{JSON: map[string]any{}, Errors: []ValidationIssue{}, Warnings: []ValidationIssue{}}
	validation := ValidateJourney(d)
	r.Errors = append(r.Errors, validation.Issues...)
	steps := map[string]JourneyStep{}
	for _, j := range d.Steps {
		steps[j.Key] = j
	}
	screens := []map[string]any{}
	routing := map[string][]string{}
	var nextScreens func(string, map[string]bool) map[string]bool
	nextScreens = func(key string, seen map[string]bool) map[string]bool {
		out := map[string]bool{}
		if seen[key] {
			return out
		}
		seen[key] = true
		j, ok := steps[key]
		if !ok {
			return out
		}
		if isJourneyQuestion(j) {
			out[FlowScreenID(key)] = true
			return out
		}
		if j.Kind == "end" || j.Kind == "handoff" {
			out["FINISH"] = true
			return out
		}
		for _, e := range journeyEdges(j) {
			for s := range nextScreens(e, seen) {
				out[s] = true
			}
		}
		return out
	}
	for _, j := range d.Steps {
		if !isJourneyQuestion(j) {
			continue
		}
		if j.Kind == "entry_menu" {
			r.Errors = append(r.Errors, journeyError(j.Key, "Use guided chat for the entry menu; its choices can launch separately published Flows"))
			continue
		}
		if j.AnswerType == "location" || j.AnswerType == "media" {
			r.Errors = append(r.Errors, journeyError(j.Key, "This request is available in guided chat; use a text address/details field for Flow mode"))
			continue
		}
		id := FlowScreenID(j.Key)
		data := map[string]any{"prompt": map[string]any{"type": "string", "__example__": flowQuestionPrompt(j)}, "error": map[string]any{"type": "string", "__example__": "Please check your answer."}, "has_error": map[string]any{"type": "boolean", "__example__": false}, "turn": map[string]any{"type": "string", "__example__": "preview"}, "options": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}}}, "__example__": []map[string]any{{"id": "example", "title": "Example option"}}}}
		label := truncateFlowLabel(j.Title, 20)
		if strings.TrimSpace(label) == "" {
			label = "Your answer"
		}
		if label != j.Title {
			r.Warnings = append(r.Warnings, journeyError(j.Key, "Flow field label is shortened to 20 characters; the full customer question remains visible"))
		}
		component := map[string]any{"type": "TextInput", "name": "answer", "label": label, "required": j.Required, "input-type": "text"}
		if j.Source != "" || len(j.Options) > 0 {
			picker := "Dropdown"
			if j.Source == "" && (len(j.Options) <= 6 || j.AnswerType == "yes_no") {
				picker = "RadioButtonsGroup"
			}
			component = map[string]any{"type": picker, "name": "answer", "label": label, "required": j.Required, "data-source": "${data.options}"}
		} else {
			switch j.AnswerType {
			case "number":
				component["input-type"] = "number"
			case "email":
				component["input-type"] = "email"
			case "phone":
				component["input-type"] = "phone"
			case "date":
				component = map[string]any{"type": "DatePicker", "name": "answer", "label": label, "required": j.Required}
			case "yes_no":
				component = map[string]any{"type": "RadioButtonsGroup", "name": "answer", "label": label, "required": j.Required, "data-source": []map[string]string{{"id": "yes", "title": "Yes"}, {"id": "no", "title": "No"}}}
			}
			if j.Kind == "quantity" {
				component["input-type"] = "number"
			}
		}
		heading := strings.TrimSpace(j.Title)
		if heading == "" || len([]rune(heading)) > 80 {
			heading = "Your details"
		}
		children := []map[string]any{
			{"type": "TextSubheading", "text": heading},
			{"type": "TextBody", "text": "${data.prompt}", "markdown": true},
			{"type": "TextBody", "text": "${data.error}", "font-weight": "bold", "visible": "${data.has_error}"},
		}
		if len([]rune(flowQuestionPrompt(j))) > 4096 {
			r.Errors = append(r.Errors, journeyError(j.Key, "Flow question text must be at most 4096 characters"))
		}
		if strings.TrimSpace(j.Help) != "" {
			if len([]rune(j.Help)) > 409 {
				r.Errors = append(r.Errors, journeyError(j.Key, "Flow help text must be at most 409 characters"))
			}
			children = append(children, map[string]any{"type": "TextCaption", "text": j.Help})
		}
		children = append(children, component, map[string]any{"type": "Footer", "label": "Next", "on-click-action": map[string]any{"name": "data_exchange", "payload": map[string]any{"answer": "${form.answer}", "turn": "${data.turn}"}}})
		if j.Source == "" && len(j.Options) > 200 {
			r.Errors = append(r.Errors, journeyError(j.Key, "Flow dropdown supports at most 200 options"))
		}
		for _, option := range j.Options {
			if len([]rune(option.Description)) > 300 {
				r.Errors = append(r.Errors, journeyError(j.Key, "Flow option descriptions must be at most 300 characters"))
			}
			if len([]rune(option.Label)) > 30 {
				r.Warnings = append(r.Warnings, journeyError(j.Key, fmt.Sprintf("Flow option %s title is shortened to 30 characters in the Flow", option.ID)))
			}
		}

		screens = append(screens, map[string]any{"id": id, "title": truncateFlowLabel(j.Title, 30), "refresh_on_back": true, "data": data, "layout": map[string]any{"type": "SingleColumnLayout", "children": []map[string]any{{"type": "Form", "name": "form", "children": children}}}})
		targets := map[string]bool{}
		for _, edge := range journeyEdges(j) {
			for target := range nextScreens(edge, map[string]bool{}) {
				targets[target] = true
			}
		}
		routing[id] = sortedJourneyKeys(targets)

		if j.Min != nil || j.Max != nil {
			r.Warnings = append(r.Warnings, journeyError(j.Key, "Numeric limits are enforced by the server before navigation"))
		}
		if j.VisibleWhen != "" {
			r.Warnings = append(r.Warnings, journeyError(j.Key, "Conditional visibility is evaluated by the data endpoint"))
		}
	}
	if len(screens) == 0 {
		r.Errors = append(r.Errors, journeyError("", "A Flow needs at least one customer input screen"))
	}
	if len(screens) >= 30 {
		r.Errors = append(r.Errors, journeyError("", "Split this journey into fewer than 30 customer screens"))
	}
	screens = append(screens, map[string]any{"id": "FINISH", "title": "Request received", "terminal": true, "success": true, "data": map[string]any{"prompt": map[string]any{"type": "string", "__example__": "Your request has been received."}}, "layout": map[string]any{"type": "SingleColumnLayout", "children": []map[string]any{{"type": "TextHeading", "text": "Request received"}, {"type": "TextBody", "text": "${data.prompt}", "markdown": true}, {"type": "TextCaption", "text": "We’ll message you in this chat"}, {"type": "Footer", "label": "Done", "on-click-action": map[string]any{"name": "complete", "payload": map[string]any{"completed": true}}}}}})
	routing["FINISH"] = []string{}
	// Meta permits refresh of the current screen and implicit reverse navigation,
	// but its routing model must declare only forward edges, never self routes.
	rank := map[string]int{}
	visited := map[string]bool{}
	var orderScreens func(string)
	orderScreens = func(key string) {
		if visited[key] {
			return
		}
		visited[key] = true
		j, ok := steps[key]
		if !ok {
			return
		}
		if isJourneyQuestion(j) {
			rank[FlowScreenID(key)] = len(rank)
		}
		for _, next := range journeyEdges(j) {
			orderScreens(next)
		}
	}
	orderScreens(d.Start)
	rank["FINISH"] = len(rank)
	forward := map[string]map[string]bool{}
	for id := range routing {
		forward[id] = map[string]bool{}
	}
	for _, j := range d.Steps {
		id := FlowScreenID(j.Key)
		for _, target := range routing[id] {
			if target == id {
				r.Warnings = append(r.Warnings, journeyError(j.Key, "Repeated answers refresh this screen through the data endpoint"))
				continue
			}
			from, to := id, target
			if rank[from] > rank[to] {
				from, to = to, from
				r.Warnings = append(r.Warnings, journeyError(j.Key, "Return navigation uses the implicit reverse route; verify this branch in the Meta test preview"))
			}
			if forward[from] != nil {
				forward[from][to] = true
			}
		}
	}
	for id, targets := range forward {
		routing[id] = sortedJourneyKeys(targets)
		for _, screen := range screens {
			if screen["id"] != id || id == "FINISH" {
				continue
			}
			form := screen["layout"].(map[string]any)["children"].([]map[string]any)[0]
			children := form["children"].([]map[string]any)
			if len(targets) == 1 && targets["FINISH"] {
				children[len(children)-1]["label"] = "Submit"
			}
		}
		if len(targets) > 10 {
			r.Errors = append(r.Errors, journeyError("", "A Flow screen can have at most 10 forward routes; simplify the branches"))
		}
	}
	r.JSON = map[string]any{"version": "7.3", "data_api_version": "3.0", "routing_model": routing, "screens": screens}
	return r
}
func truncateFlowLabel(value string, max int) string {
	r := []rune(value)
	if len(r) > max {
		return string(r[:max])
	}
	return value
}

// Keep the full question in Body: server-rendered values can exceed the 80-character heading limit.
func flowQuestionPrompt(j JourneyStep) string {
	if strings.TrimSpace(j.Text) != "" {
		return j.Text
	}
	if strings.TrimSpace(j.Title) != "" {
		return j.Title
	}
	return "Please enter your answer."
}
