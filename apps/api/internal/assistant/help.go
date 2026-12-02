package assistant

import (
	"embed"
	"sort"
	"strings"
	"unicode"
)

//go:embed help/*.md
var helpCorpus embed.FS

type helpSection struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Source  string `json:"source"`
}

func helpAnswer(question string) []helpSection {
	type scored struct {
		section helpSection
		score   int
	}
	terms := strings.FieldsFunc(strings.ToLower(question), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' })
	stop := map[string]bool{"how": true, "do": true, "i": true, "to": true, "the": true, "a": true, "my": true, "in": true, "can": true, "is": true, "and": true}
	entries, _ := helpCorpus.ReadDir("help")
	candidates := []scored{}
	for _, entry := range entries {
		b, err := helpCorpus.ReadFile("help/" + entry.Name())
		if err != nil {
			continue
		}
		for _, part := range strings.Split(string(b), "# ") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			title, body, _ := strings.Cut(part, "\n")
			score := 0
			seen := map[string]bool{}
			for _, term := range terms {
				if stop[term] || seen[term] {
					continue
				}
				seen[term] = true
				if strings.Contains(strings.ToLower(title), term) {
					score += 5
				}
				score += strings.Count(strings.ToLower(body), term)
			}
			if score > 0 {
				candidates = append(candidates, scored{helpSection{title, strings.TrimSpace(body), "help/" + entry.Name()}, score})
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score == candidates[j].score {
			return candidates[i].section.Source < candidates[j].section.Source
		}
		return candidates[i].score > candidates[j].score
	})
	result := []helpSection{}
	for i := 0; i < len(candidates) && i < 2; i++ {
		result = append(result, candidates[i].section)
	}
	return result
}
