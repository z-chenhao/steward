package app

import (
	"bytes"
	"context"
	"reflect"

	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
)

// Read the accepted view and its original stylesheet, then confirm the
// publication and Guardian checks after reading package resources.
func readStyledView[V any](ctx context.Context, a *App, ref, service string, lookup func(context.Context, string) (V, string, error), same func(V, V) bool, allowed func(V, rsi.Package) bool) (V, []byte, error) {
	var zero V
	accepted, graph, err := lookup(ctx, ref)
	if err != nil {
		return zero, nil, err
	}
	host := a.Plugins()
	pkg, err := frozenComponentPackage(ctx, host, graph, service)
	if err != nil {
		return zero, nil, err
	}
	if allowed != nil && !allowed(accepted, pkg) {
		return zero, nil, rsi.ErrInvalid
	}
	styles, err := readUIAsset(host.Catalog, pkg, declaredUIStyles(pkg), contract.StylesResource)
	if err != nil {
		return zero, nil, err
	}
	current, currentGraph, err := lookup(ctx, ref)
	if err != nil {
		return zero, nil, err
	}
	if graph != currentGraph || !same(accepted, current) {
		return zero, nil, rsi.ErrConflict
	}
	if err := host.Store.CheckGraph(ctx, graph); err != nil {
		return zero, nil, err
	}
	return accepted, styles, nil
}

func readFrozenViewFacts[V any](ctx context.Context, a *App, ref, service string, lookup func(context.Context, string) (V, ui.Component, string, error), extra ...string) (V, ui.Component, error) {
	var zero V
	accepted, facts, graph, err := lookup(ctx, ref)
	if err != nil {
		return zero, ui.Component{}, err
	}
	host := a.Plugins()
	if _, err := frozenComponentPackage(ctx, host, graph, service, extra...); err != nil {
		return zero, ui.Component{}, err
	}
	current, currentFacts, currentGraph, err := lookup(ctx, ref)
	if err != nil {
		return zero, ui.Component{}, err
	}
	if currentGraph != graph || !reflect.DeepEqual(current, accepted) || currentFacts.Name != facts.Name || !bytes.Equal(currentFacts.Props, facts.Props) {
		return zero, ui.Component{}, rsi.ErrConflict
	}
	if err := host.Store.CheckGraph(ctx, graph); err != nil {
		return zero, ui.Component{}, err
	}
	return accepted, facts, nil
}

func exportFrozenView[Export, View any](ctx context.Context, a *App, ref string, rows []int, lookup func(context.Context, string, []int) (Export, string, error), readView func(context.Context, string) (View, error)) (Export, error) {
	var zero Export
	original, graph, err := lookup(ctx, ref, rows)
	if err != nil {
		return zero, err
	}
	if _, err = readView(ctx, ref); err != nil {
		return zero, err
	}
	current, currentGraph, err := lookup(ctx, ref, rows)
	if err != nil {
		return zero, err
	}
	if graph != currentGraph || !reflect.DeepEqual(original, current) {
		return zero, rsi.ErrConflict
	}
	if err = a.Plugins().Store.CheckGraph(ctx, graph); err != nil {
		return zero, err
	}
	return original, nil
}

func declaredUIStyles(pkg rsi.Package) contract.ViewResource {
	resource := contract.ViewResource{Name: contract.StylesResource}
	for _, role := range pkg.Manifest.Resources {
		if role.Kind == "view" && role.Name == contract.StylesResource {
			for _, file := range pkg.Manifest.Files {
				if file.Path == role.Path {
					resource.Digest = file.Digest
				}
			}
		}
	}
	return resource
}
