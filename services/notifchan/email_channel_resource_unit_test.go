package notifchan

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
)

func idSet(ids ...string) types.Set {
	vals := make([]attr.Value, len(ids))
	for i, id := range ids {
		vals[i] = types.StringValue(id)
	}
	return types.SetValueMust(types.StringType, vals)
}

func emailModel(everyone bool, teamIDs, userIDs types.Set) *emailChannelModel {
	return &emailChannelModel{
		channelModel: channelModel{Name: types.StringValue("acc")},
		Everyone:     types.BoolValue(everyone),
		TeamIDs:      teamIDs,
		UserIDs:      userIDs,
	}
}

func TestEmailToAPI_everyoneSendsEmptyLists(t *testing.T) {
	p, diags := emailToAPI(context.Background(), emailModel(true, idSet(), idSet()))
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)

	// The spec requires both lists: they must go as [], not null.
	b, err := json.Marshal(p)
	require.NoError(t, err)
	require.JSONEq(t, `{"everyone": true, "teamIds": [], "userIds": []}`, string(b))
}

func TestEmailToAPI_lists(t *testing.T) {
	p, diags := emailToAPI(context.Background(), emailModel(false, idSet("7"), idSet("3", "5")))
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)
	require.False(t, p.Everyone)
	require.Equal(t, []uint64{7}, p.TeamIDs)
	require.ElementsMatch(t, []uint64{3, 5}, p.UserIDs)
}

func TestEmailToAPI_rejectsNonNumericID(t *testing.T) {
	_, diags := emailToAPI(context.Background(), emailModel(false, idSet("x"), idSet()))
	require.True(t, diags.HasError())
}

func TestEmailFromAPI_roundTripsAudience(t *testing.T) {
	dst := emailModel(true, types.SetNull(types.StringType), types.SetNull(types.StringType))
	diags := applyServed(t, &emailKind, api.EmailParams{TeamIDs: []uint64{7}, UserIDs: []uint64{}}, dst)
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)

	require.False(t, dst.Everyone.ValueBool())
	require.True(t, dst.TeamIDs.Equal(idSet("7")))
	// An empty list reads back as an empty set, which equals the schema default.
	require.True(t, dst.UserIDs.Equal(idSet()))
}

func TestEmailFromAPI_rejectsOtherType(t *testing.T) {
	var ch api.NotificationChannel
	require.NoError(t, json.Unmarshal([]byte(`{"type": "telegram", "params": {"chatId": 1}}`), &ch))
	r := &channelResource[emailChannelModel, api.EmailParams, *emailChannelModel]{kind: &emailKind}
	diags := r.apply(context.Background(), &ch, emailModel(true, idSet(), idSet()))
	require.True(t, diags.HasError())
}

func TestValidateEmailAudience(t *testing.T) {
	tests := []struct {
		name     string
		everyone types.Bool
		teamIDs  types.Set
		userIDs  types.Set
		wantErr  bool
	}{
		{"everyone", types.BoolValue(true), idSet(), idSet(), false},
		{"teams", types.BoolValue(false), idSet("1"), idSet(), false},
		{"users", types.BoolValue(false), idSet(), idSet("2"), false},
		{"everyone and a list", types.BoolValue(true), idSet(), idSet("2"), true},
		{"no one", types.BoolValue(false), idSet(), idSet(), true},
		{"unknown list", types.BoolValue(false), types.SetUnknown(types.StringType), idSet(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var diags diag.Diagnostics
			validateEmailAudience(&emailChannelModel{
				Everyone: tt.everyone, TeamIDs: tt.teamIDs, UserIDs: tt.userIDs,
			}, &diags)
			require.Equal(t, tt.wantErr, diags.HasError(), "diags: %v", diags)
		})
	}
}
