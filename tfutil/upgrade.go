package tfutil

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// DropAttributes returns a StateUpgrader that removes the named top-level
// attributes from a stored state and keeps every other one as it is. A
// resource that removes attributes bumps its schema version and maps the
// prior version to it, so a state stored before the removal reads under the
// current schema and plans no change.
//
// The framework reads the result strictly against the current schema: a
// stored attribute that the schema lacks and names does not list fails the
// upgrade.
func DropAttributes(names ...string) resource.StateUpgrader {
	return resource.StateUpgrader{
		StateUpgrader: func(_ context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			if req.RawState == nil || req.RawState.JSON == nil {
				resp.Diagnostics.AddError("upgrade state", "the stored state holds no JSON")
				return
			}
			var attrs map[string]json.RawMessage
			if err := json.Unmarshal(req.RawState.JSON, &attrs); err != nil {
				resp.Diagnostics.AddError("upgrade state", "decode the stored state: "+err.Error())
				return
			}
			for _, name := range names {
				delete(attrs, name)
			}
			b, err := json.Marshal(attrs)
			if err != nil {
				resp.Diagnostics.AddError("upgrade state", "encode the upgraded state: "+err.Error())
				return
			}
			resp.DynamicValue = &tfprotov6.DynamicValue{JSON: b}
		},
	}
}
