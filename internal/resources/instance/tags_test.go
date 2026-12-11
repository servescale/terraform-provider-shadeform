package instance

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func tagSet(members ...types.String) types.Set {
	values := make([]attr.Value, len(members))
	for i, member := range members {
		values[i] = member
	}
	return types.SetValueMust(types.StringType, values)
}

func TestTagPayload(t *testing.T) {
	maximum := strings.Repeat("é", 200)
	for _, tc := range []struct {
		name string
		tags types.Set
		body string // Empty means reject before sending a request.
	}{
		{"omitted", types.SetNull(types.StringType), "{}"},
		{"clear", tagSet(), `{"tags":[]}`},
		{"serialized_keys", tagSet(types.StringValue("record=s3://example/team=one.tfstate"), types.StringValue("owner=team@example.org")), `{"tags":["owner=team@example.org","record=s3://example/team=one.tfstate"]}`},
		{"maximum", tagSet(types.StringValue(maximum)), `{"tags":["` + maximum + `"]}`},
		{"over_limit", tagSet(types.StringValue(maximum + "é")), ""},
		{"unknown_set", types.SetUnknown(types.StringType), ""},
		{"unknown_member", tagSet(types.StringUnknown()), ""},
		{"null_member", tagSet(types.StringNull()), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]interface{}{}
			diags := addTags(context.Background(), body, tc.tags)
			if tc.body == "" {
				if !diags.HasError() || len(body) != 0 {
					t.Fatalf("invalid tags produced body %v and diagnostics %v", body, diags)
				}
				return
			}
			payloadNoErrors(t, diags)
			got, err := json.Marshal(body)
			if err != nil || string(got) != tc.body {
				t.Fatalf("encoded body = %s, error = %v, want %s", got, err, tc.body)
			}
		})
	}
}

func TestManagedTagReadback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		raw   interface{}
		want  types.Set
		valid bool
	}{
		{"no_remote_tags", nil, tagSet(), true},
		{"empty_array", []interface{}{}, tagSet(), true},
		{"unordered_duplicates", []interface{}{"b", "a", "b"}, tagSet(types.StringValue("a"), types.StringValue("b")), true},
		{"missing_requested_tag", nil, tagSet(types.StringValue("a")), false},
		{"wrong_type", "a", tagSet(), false},
		{"invalid_member", []interface{}{nil}, tagSet(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := InstanceResourceModel{Id: types.StringValue("test-id"), Tags: tc.want}
			got := confirmTags(context.Background(), plan, map[string]interface{}{"tags": tc.raw})
			if got.HasError() == tc.valid {
				t.Fatalf("unexpected diagnostics: %v", got)
			}
		})
	}
}
