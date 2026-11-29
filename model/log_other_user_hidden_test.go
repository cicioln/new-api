package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatLogOtherJSONHidesUpstreamModelFromUsers(t *testing.T) {
	raw := `{"model_ratio":1,"is_model_mapped":true,"upstream_model_name":"deepseek/deepseek-v4.1-flash-1017-free","response_model":{"requested_model":"a","returned_model":"group/auto"}}`

	var user map[string]any
	require.NoError(t, json.Unmarshal([]byte(formatLogOtherJSON(raw, logOtherVisibilityUser)), &user))
	assert.NotContains(t, user, "is_model_mapped")
	assert.NotContains(t, user, "upstream_model_name")
	assert.NotContains(t, user, "response_model")
	assert.Contains(t, user, "model_ratio")

	var admin map[string]any
	require.NoError(t, json.Unmarshal([]byte(formatLogOtherJSON(raw, logOtherVisibilityAdmin)), &admin))
	assert.Equal(t, "deepseek/deepseek-v4.1-flash-1017-free", admin["upstream_model_name"])
	assert.Contains(t, admin, "response_model")
}
