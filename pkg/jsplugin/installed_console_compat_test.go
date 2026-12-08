package jsplugin

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstalledConsoleKeyRetainsTaskAndChannelResolution(t *testing.T) {
	for _, key := range []string{"connect", "referral", "service-status"} {
		t.Run(key, func(t *testing.T) {
			source := routingTestPluginSource(key, 50, `["legacy-model"]`, `routes: [
				{method: "POST", path: "/vendor/jobs", type: "submit", action: "generate", decode: "decodeJob", render: "renderJob"}
			],`, `export const native = {
				decodeJob: function(ctx) { return {kind: "submit", model: "legacy-model", requestBody: ctx.body.value}; },
				renderJob: function(ctx, task) { return task; }
			};`)
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, "reserved path segment")
			loaded, err := CompileInstalledPlugin(source, Options{Key: key})
			require.NoError(t, err)
			registry := NewRegistry()
			require.NoError(t, registry.ReplaceOverrides([]*LoadedPlugin{loaded}))
			byKey, ok := registry.Get(key)
			require.True(t, ok)
			assert.Same(t, loaded, byKey)
			assert.Equal(t, []*LoadedPlugin{loaded}, registry.PluginsByChannelType(50))
			byModel, ok := registry.Generation().GetByModel("legacy-model")
			require.True(t, ok)
			assert.Same(t, loaded, byModel)
			_, ok = registry.Generation().LookupDeclaredRoute("POST", "/vendor/jobs")
			assert.True(t, ok)
			_, ok = registry.Generation().LookupDeclaredRoute("POST", "/"+key+"/vendor/jobs")
			assert.False(t, ok)
			require.Len(t, loaded.SuppressedRouteBindings(), 1)
			assert.Equal(t, "/"+key+"/vendor/jobs", loaded.SuppressedRouteBindings()[0].Route.Path)
			_, err = loaded.Engine.Export(context.Background(), "meta")
			require.NoError(t, err, "the restored runtime remains executable")
		})
	}
}

func TestInstalledConsoleRouteIsSuppressedWithoutLosingPinnedRoute(t *testing.T) {
	source := routingTestPluginSource("legacy-console-route", 0, `["legacy-model"]`, `routes: [
		{method: "POST", path: "/connect/jobs", type: "submit", action: "generate", decode: "decodeJob", render: "renderJob"},
		{method: "POST", path: "/connect-vendor/jobs", type: "submit", action: "generate", decode: "decodeJob", render: "renderJob"}
	],`, `export const native = {
		decodeJob: function(ctx) { return {kind: "submit", model: "legacy-model", requestBody: ctx.body.value}; },
		renderJob: function(ctx, task) { return task; }
	};`)
	_, err := CompilePlugin(source, Options{})
	require.ErrorContains(t, err, "reserved namespace /connect")
	plugin, err := CompileInstalledPlugin(source, Options{Key: "legacy-console-route"})
	require.NoError(t, err)
	paths := make([]string, 0)
	for _, binding := range PluginRouteBindings(plugin) {
		paths = append(paths, binding.Route.Path)
	}
	assert.NotContains(t, paths, "/connect/jobs")
	assert.Contains(t, paths, "/legacy-console-route/connect/jobs")
	assert.Contains(t, paths, "/connect-vendor/jobs")
	require.Len(t, plugin.SuppressedRouteBindings(), 1)
	assert.Equal(t, "/connect/jobs", plugin.SuppressedRouteBindings()[0].Route.Path)
}

func TestInstalledPluginCompatibilityDoesNotRelaxOtherHostNamespaces(t *testing.T) {
	for _, key := range []string{"api", "security", "assets"} {
		t.Run(key, func(t *testing.T) {
			source := routingTestPluginSource(key, 0, `["legacy-model"]`, "", "")
			_, err := CompileInstalledPlugin(source, Options{Key: key})
			require.ErrorContains(t, err, "reserved path segment")
		})
	}
	source := routingTestPluginSource("legacy-bound", 0, `["legacy-model"]`, "", "")
	_, err := CompileInstalledPlugin(source, Options{})
	require.ErrorContains(t, err, "installed plugin key is required")
	_, err = CompileInstalledPlugin(source, Options{Key: "different-row"})
	require.ErrorContains(t, err, "does not match source key")
	for _, path := range []string{"/security/jobs", "/assets/jobs", "/:prefix/jobs"} {
		malformed := routingTestPluginSource("legacy-bound", 0, `["legacy-model"]`,
			fmt.Sprintf(`routes: [{method: "GET", path: %q, type: "dynamic"}],`, path),
			`export const native = {decodeRequest: function() { return {}; }, renderResponse: function() { return {}; }};`)
		_, err = CompileInstalledPlugin(malformed, Options{Key: "legacy-bound"})
		require.ErrorContains(t, err, "reserved namespace")
	}
}
