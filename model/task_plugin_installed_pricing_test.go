package model

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstalledConsolePluginRetainsPricingModels(t *testing.T) {
	setupTaskPluginModelTest(t)
	for _, key := range []string{"connect", "referral", "service-status"} {
		source := fmt.Sprintf(`
export const meta = {apiVersion: 1, key: %q, name: "Legacy", version: "1.0.0", author: {name: "Test"}, models: ["legacy-model"], fetchMode: "per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, key)
		require.NoError(t, SaveTaskPlugin(&TaskPlugin{
			Key: key, APIVersion: 1, Version: "1.0.0", Source: LongText(source),
			SourceHash: "legacy-hash", Enabled: true,
		}))
		models, err := installedTaskPluginModels(key)
		require.NoError(t, err)
		assert.Equal(t, []string{"legacy-model"}, models)
	}
}
