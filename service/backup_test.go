package service

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestBackupOperationBindsRawBodyAndRevision(t *testing.T) {
	one, err := BackupManageOperation("schedule", "", 1, []byte(`{"enabled":true}`))
	require.NoError(t, err)
	two, err := BackupManageOperation("schedule", "", 2, []byte(`{"enabled":true}`))
	require.NoError(t, err)
	three, err := BackupManageOperation("schedule", "", 1, []byte(`{"enabled":false}`))
	require.NoError(t, err)
	require.NotEqual(t, string(one.Context), string(two.Context))
	require.NotEqual(t, string(one.Context), string(three.Context))
	var fields map[string]json.RawMessage
	require.NoError(t, common.Unmarshal(one.Context, &fields))
	fields["secret"] = json.RawMessage(`"fixture"`)
	_, err = BindBackupOperation(one, fields)
	require.Error(t, err)
}
