package ui

import "github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"

// FormDisplay projects accepted fields and defaults for static rendering.
func FormDisplay(view contract.FormView) FormView {
	display := FormView{Props: FormProps{Title: view.Title, SubmitLabel: view.SubmitLabel, Fields: []FormField{}}, Defaults: map[string]string{}}
	for _, field := range view.Fields {
		item := FormField{Name: field.Name, Label: field.Label, Type: field.Type, Required: field.Required, Min: field.Min, Max: field.Max}
		for _, option := range field.Options {
			item.Options = append(item.Options, FormOption{Value: option.Value, Label: option.Label})
		}
		display.Props.Fields = append(display.Props.Fields, item)
		display.Defaults[field.Name] = field.Default
	}
	return display
}
