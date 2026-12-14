package ai

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"sort"
	"strings"
	"text/template"
)

//go:embed prompts/*.tmpl
var promptFS embed.FS

// RenderPrompt renders an embedded prompt template.
func RenderPrompt(name string, data any) (string, error) {
	raw, err := promptFS.ReadFile("prompts/" + name + ".tmpl")
	if err != nil {
		return "", err
	}
	tmpl, err := template.New(name).Option("missingkey=zero").Parse(string(raw))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// PromptVersion returns a short content hash identifying a prompt template.
func PromptVersion(name string) string {
	raw, err := promptFS.ReadFile("prompts/" + name + ".tmpl")
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:6])
}

// PromptNames lists embedded prompt template names.
func PromptNames() []string {
	entries, err := promptFS.ReadDir("prompts")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmpl") {
			out = append(out, strings.TrimSuffix(e.Name(), ".tmpl"))
		}
	}
	sort.Strings(out)
	return out
}
