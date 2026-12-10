package provider

import (
	"io"
	"net/http"
	"strings"
	"testing"

	framework "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/shadeform/terraform-provider-shadeform/internal/provider/provider_shadeform"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestProviderAPIKey(t *testing.T) {
	p := New("test")()
	ctx := t.Context()
	var schema framework.SchemaResponse
	p.Schema(ctx, framework.SchemaRequest{}, &schema)
	server := providerserver.NewProtocol6(p)()

	for _, tc := range []struct {
		name        string
		configured  any
		environment string
		wantKey     string
		wantError   string
	}{
		{name: "omitted uses environment", environment: "env-key", wantKey: "env-key"},
		{name: "empty uses environment", configured: "", environment: "env-key", wantKey: "env-key"},
		{name: "configured only", configured: "config-key", wantKey: "config-key"},
		{name: "configured wins", configured: "config-key", environment: "env-key", wantKey: "config-key"},
		{name: "missing", wantError: "Missing API Key"},
		{name: "empty without environment", configured: "", wantError: "Missing API Key"},
		{name: "unknown without environment", configured: tftypes.UnknownValue, wantError: "Unknown API Key"},
		{name: "unknown with environment", configured: tftypes.UnknownValue, environment: "env-key", wantError: "Unknown API Key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SHADEFORM_API_KEY", tc.environment)
			raw := tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), map[string]tftypes.Value{
				"api_key": tftypes.NewValue(tftypes.String, tc.configured),
			})
			wire, err := tfprotov6.NewDynamicValue(raw.Type(), raw)
			if err != nil {
				t.Fatal(err)
			}
			validated, err := server.ValidateProviderConfig(ctx, &tfprotov6.ValidateProviderConfigRequest{Config: &wire})
			if err != nil || len(validated.Diagnostics) != 0 {
				t.Fatalf("static validation: %v, %v", err, validated.Diagnostics)
			}

			var resp framework.ConfigureResponse
			p.Configure(ctx, framework.ConfigureRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: raw}}, &resp)
			if tc.wantError != "" {
				errs := resp.Diagnostics.Errors()
				if len(errs) != 1 || errs[0].Summary() != tc.wantError || resp.ResourceData != nil || resp.DataSourceData != nil {
					t.Fatalf("expected %q and no client, got %+v", tc.wantError, resp)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			client, ok := resp.ResourceData.(*provider_shadeform.Client)
			if !ok || client == nil || resp.DataSourceData != client {
				t.Fatal("expected a shared client for resources and data sources")
			}
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			var sentKey string
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				sentKey = req.Header.Get("X-API-KEY")
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			})
			if _, err := client.GetInstanceTypes(nil); err != nil {
				t.Fatal(err)
			}
			if sentKey != tc.wantKey {
				t.Fatal("unexpected API key in request header")
			}
		})
	}
}
