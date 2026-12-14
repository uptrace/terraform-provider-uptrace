package monitor

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"
)

// The provider sends quietResolveAfter only when the plan holds it: a server
// older than the key refuses a request that names it (terraform:QS-2), and a
// new monitor that omits it takes the server default.
func TestErrorParamsToAPI_sendsTheQuietExpiryOnlyWhenSet(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expiry types.String
		want   any
	}{
		{"set", types.StringValue("3d"), float64(259_200_000)},
		{"null", types.StringNull(), nil},
		{"unknown", types.StringUnknown(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &errorParamsModel{
				Metrics:           []metricAliasModel{{Name: types.StringValue("uptrace_tracing_logs"), Alias: types.StringValue("$logs")}},
				Query:             types.StringValue("sum($logs) | group by _group_id"),
				QuietResolveAfter: tc.expiry,
			}
			var diags diag.Diagnostics
			obj := paramsToObject(context.Background(), errorKind, m, &diags)
			require.False(t, diags.HasError(), "%v", diags)
			out, diags := errorKind.toAPI(context.Background(), obj)
			require.False(t, diags.HasError(), "%v", diags)

			raw, err := json.Marshal(out)
			require.NoError(t, err)
			var keys map[string]any
			require.NoError(t, json.Unmarshal(raw, &keys))
			sent, ok := keys["quietResolveAfter"]
			require.Equal(t, tc.want != nil, ok, "request params: %s", raw)
			require.Equal(t, tc.want, sent, "request params: %s", raw)
		})
	}
}
