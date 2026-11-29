package skill

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"

	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/skill"
	"github.com/z-chenhao/assistant/internal/tool"
)

// IncludeIntelligentUI adds a versioned built-in method to the existing frozen
// Skill surface. It grants no rendering authority to Worker roles.
func IncludeIntelligentUI(defs []tool.Definition) ([]tool.Definition, error) {
	archive := skillfiles.LegacyV1()
	files := map[string]string{}
	_ = fs.WalkDir(archive, "intelligent_ui", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			b, e := fs.ReadFile(archive, path)
			if e != nil {
				return e
			}
			files[path[len("intelligent_ui/"):]] = string(b)
		}
		return nil
	})
	raw, _ := json.Marshal(files)
	version := sum(raw)
	summary := Summary{Name: "intelligent_ui", Description: "Present a compact native component or interactive visual when it makes an answer easier to understand, compare, or explore.", Version: version}
	out := append([]tool.Definition(nil), defs...)
	for i := range out {
		if out[i].Spec.Name != "builtin__skill_list" && out[i].Spec.Name != "builtin__skill_view" {
			continue
		}
		if out[i].Spec.Name == "builtin__skill_list" {
			var entries []Summary
			found := false
			for _, resource := range out[i].Spec.PromptContext {
				if resource.Kind == "skill_index" {
					found = json.Unmarshal([]byte(resource.Text), &entries) == nil
					break
				}
			}
			if !found {
				return nil, errors.New("unavailable frozen Skill catalog")
			}
			for _, entry := range entries {
				if entry.Name == summary.Name {
					return nil, errors.New("intelligent_ui is a reserved builtin Skill")
				}
			}
			entries = append(entries, summary)
			metadata, _ := json.Marshal(entries)
			out[i].Spec.Description = listDescription
			out[i].Spec.PromptContext = []tool.PromptContext{{Kind: "skill_index", Source: "skills:" + sum(metadata), Text: string(metadata)}}
			out[i].Execute = func(_ context.Context, args string) tool.Result { return skillListing(entries, args) }
		}
		if out[i].Spec.Name == "builtin__skill_view" {
			out[i].Spec.Description = viewDescription
			old := out[i].Execute
			out[i].Execute = func(ctx context.Context, args string) tool.Result {
				request, ok := parseView(args)
				if !ok {
					return tool.Failure("INVALID_ARGUMENT")
				}
				if request.Name != summary.Name {
					return old(ctx, args)
				}
				if request.Path == "" {
					request.Path = "SKILL.md"
				}
				content, ok := files[request.Path]
				if !ok {
					return tool.Failure("NOT_FOUND")
				}
				return tool.Result{Text: content}
			}
		}
		out[i].Spec.ResourceHash = sum([]byte(out[i].Spec.ResourceHash + version))
	}
	return out, nil
}

// IntelligentUISummary validates the reserved built-in name without broadening
// the user catalog's naming rules. Text comes from the sealed owning package.
func IntelligentUISummary(raw []byte) (Summary, error) {
	front, err := parseFrontmatter("intelligent_ui", raw)
	if err != nil {
		return Summary{}, err
	}
	return Summary{Name: front.Name, Description: front.Description, Version: sum(raw)}, nil
}
