package instance

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type tagValidator struct{}

const tagRequirement = "Each tag must be a non-null string of at most 200 characters."

func (tagValidator) Description(context.Context) string {
	return tagRequirement
}

func (v tagValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (tagValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	resp.Diagnostics.Append(validateTags(req.Path, req.ConfigValue)...)
}

func validateTags(attribute path.Path, tags types.Set) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, element := range tags.Elements() {
		tag := element.(types.String)
		if tag.IsNull() || utf8.RuneCountInString(tag.ValueString()) > 200 {
			diags.AddAttributeError(attribute, "Invalid instance tag", tagRequirement)
			break
		}
	}
	return diags
}

// A null set omits the field on both create and update. A known empty set
// must serialize as [] even when no strings were appended.
func addTags(ctx context.Context, body map[string]interface{}, tags types.Set) diag.Diagnostics {
	var diags diag.Diagnostics
	if tags.IsNull() {
		return diags
	}
	diags.Append(validateTags(path.Root("tags"), tags)...)
	if diags.HasError() {
		return diags
	}
	values := []string{}
	diags.Append(tags.ElementsAs(ctx, &values, false)...)
	if !diags.HasError() {
		slices.Sort(values)
		body["tags"] = values
	}
	return diags
}

func remoteTags(ctx context.Context, info map[string]interface{}) (types.Set, diag.Diagnostics) {
	var diags diag.Diagnostics
	values := []string{}
	if raw := info["tags"]; raw != nil {
		array, ok := raw.([]interface{})
		if !ok {
			diags.AddError("Invalid instance tags", "Shadeform returned tags that were neither an array nor null.")
			return types.SetNull(types.StringType), diags
		}
		for _, element := range array {
			tag, ok := element.(string)
			if !ok {
				diags.AddError("Invalid instance tag", "Shadeform returned a non-string member in the tags array.")
				return types.SetNull(types.StringType), diags
			}
			values = append(values, tag)
		}
	}
	slices.Sort(values)
	return types.SetValueFrom(ctx, types.StringType, slices.Compact(values))
}

func confirmTags(ctx context.Context, plan InstanceResourceModel, info map[string]interface{}) diag.Diagnostics {
	if plan.Tags.IsNull() {
		return nil
	}
	remote, diags := remoteTags(ctx, info)
	if !diags.HasError() && !plan.Tags.Equal(remote) {
		diags.AddAttributeError(path.Root("tags"), "Instance tags differ after apply",
			fmt.Sprintf("Shadeform returned different tags than requested for instance %s.", plan.Id.ValueString()))
	}
	return diags
}
