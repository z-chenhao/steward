package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/plugin/webworkbench"
	"github.com/z-chenhao/assistant/internal/plugin/webworkbench/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func TestWorkbenchStylePermissionsMatchOriginal(t *testing.T) {
	slots := sha256.New()
	for _, selector := range slices.Sorted(maps.Keys(workbenchStyleSlots)) {
		properties := strings.Fields(workbenchStyleSlots[selector])
		slices.Sort(properties)
		fmt.Fprintf(slots, "%s\x00%s\n", selector, strings.Join(properties, "\x00"))
	}
	const originalSlots = "a5fe68ea1fdc9c1c98cb77ab5d8fefe3da5e41f1f798af971f9f8bfb85877b71"
	if got := fmt.Sprintf("%x", slots.Sum(nil)); got != originalSlots {
		t.Fatalf("Workbench stylesheet slots changed: %s", got)
	}
	values := sha256.New()
	for _, property := range slices.Sorted(maps.Keys(workbenchStyleOriginalValues)) {
		choices := slices.Sorted(maps.Keys(workbenchStyleOriginalValues[property]))
		if len(choices) > 0 {
			fmt.Fprintf(values, "%s\x00%s\n", property, strings.Join(choices, "\x00"))
		}
	}
	const originalValues = "1ab8b903487fd45e8bd136aec4c10705d1a41a332767aa964674865abe6b80bd"
	if got := fmt.Sprintf("%x", values.Sum(nil)); got != originalValues {
		t.Fatalf("Workbench stylesheet values changed: %s", got)
	}
	const originalStylesheet = "891478d50e7b5fd27eaab4ddde217b25fda0afa5653e7cf418f0069e11761b5e"
	result, err := webworkbench.Plugin().Services[contract.Service](context.Background(), rsiplugin.Call{Input: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	var presentation contract.Presentation
	if err := json.Unmarshal(result.Output, &presentation); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(presentation.Stylesheet.Source))); got != originalStylesheet {
		t.Fatalf("Workbench stylesheet delivered by the original plugin changed: %s", got)
	}
}

func TestWorkbenchCapturedStylesheetIsPassive(t *testing.T) {
	p := originalWorkbenchPresentation(t)
	if err := validateWorkbenchStylesheet(p.Stylesheet.Source); err != nil {
		t.Fatal(err)
	}
}

func TestWorkbenchStylesRejectNetworkPrivateSelectorsAndEscapes(t *testing.T) {
	original := originalWorkbenchPresentation(t).Stylesheet.Source
	for _, source := range []string{
		original + `.task-rule-name{background:url(/private)}`,
		original + `[data-secret]{display:none}`,
		original + `.task-rule-name{color:expression(alert(1))}`,
		original + `@import "/private";`,
		original + `.task-rule-name{content:attr(data-private)}`,
		original + `.task-rule-name{background:u\72l(/private)}`,
	} {
		if validateWorkbenchStylesheet(source) == nil {
			t.Fatal("unsafe candidate stylesheet admitted")
		}
	}
	changed := strings.Replace(original, "font-size:15px;font-weight:550", "font-size:17px;font-weight:550", 1)
	if err := validateWorkbenchStylesheet(changed); err != nil {
		t.Fatal("bounded independent typography iteration rejected", err)
	}
}
