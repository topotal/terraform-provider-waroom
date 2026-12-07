package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/topotal/waroom-client-go/waroom"
)

func TestDeletionProtected(t *testing.T) {
	tests := []struct {
		in   types.Bool
		want bool
	}{
		{in: types.BoolValue(true), want: true},
		{in: types.BoolValue(false), want: false},
		{in: types.BoolNull(), want: true},
		{in: types.BoolUnknown(), want: true},
	}
	for _, tt := range tests {
		if got := deletionProtected(tt.in); got != tt.want {
			t.Errorf("deletionProtected(%s) = %t, want %t", tt.in, got, tt.want)
		}
	}
}

// testServiceResourceWithServer returns a ServiceResource whose client talks to handler,
// and a counter of the DELETE requests it received.
func testServiceResourceWithServer(t *testing.T, handler http.HandlerFunc) (*ServiceResource, *int) {
	t.Helper()
	var deletes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes++
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)

	client, err := waroom.NewClient(context.Background(), waroom.WithBaseURL(srv.URL), waroom.WithAPIKey("test"))
	if err != nil {
		t.Fatalf("create client: %s", err)
	}
	return &ServiceResource{client: client}, &deletes
}

func testServiceState(t *testing.T, r *ServiceResource, model ServiceResourceModel) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	var schemaResp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	state := tfsdk.State{Schema: schemaResp.Schema}
	if diags := state.Set(ctx, &model); diags.HasError() {
		t.Fatalf("set state: %v", diags)
	}
	return state
}

func TestServiceResource_Delete(t *testing.T) {
	tests := []struct {
		name        string
		protection  types.Bool
		status      int
		wantDeletes int
		wantErr     string
	}{
		{name: "protected", protection: types.BoolValue(true), wantErr: "Service Deletion Protected"},
		{name: "null counts as protected", protection: types.BoolNull(), wantErr: "Service Deletion Protected"},
		{name: "deleted", protection: types.BoolValue(false), status: http.StatusNoContent, wantDeletes: 1},
		{name: "already deleted", protection: types.BoolValue(false), status: http.StatusNotFound, wantDeletes: 1},
		{name: "server error", protection: types.BoolValue(false), status: http.StatusInternalServerError, wantDeletes: 1, wantErr: "Client Error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, deletes := testServiceResourceWithServer(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodDelete || req.URL.Path != "/api/v0/services/svc" {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				if tt.status == http.StatusNotFound {
					_, _ = w.Write([]byte(`{"error":"Not found"}`))
				}
			})
			state := testServiceState(t, r, ServiceResourceModel{
				Id:                 types.StringValue("svc"),
				Name:               types.StringValue("svc"),
				DeletionProtection: tt.protection,
			})

			resp := fwresource.DeleteResponse{State: state}
			r.Delete(context.Background(), fwresource.DeleteRequest{State: state}, &resp)

			if *deletes != tt.wantDeletes {
				t.Errorf("DELETE requests = %d, want %d", *deletes, tt.wantDeletes)
			}
			if tt.wantErr == "" {
				if resp.Diagnostics.HasError() {
					t.Errorf("unexpected diagnostics: %v", resp.Diagnostics)
				}
				return
			}
			if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != tt.wantErr {
				t.Errorf("diagnostics = %v, want an error %q", resp.Diagnostics, tt.wantErr)
			}
		})
	}
}

func TestServiceResource_ReadDefaultsNullDeletionProtection(t *testing.T) {
	r, _ := testServiceResourceWithServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"services":[{"name":"svc","labels":[]}],"response_metadata":{"current_page":1,"next_page":null,"prev_page":null,"total_pages":1,"total_count":1}}`))
	})

	for _, in := range []types.Bool{types.BoolNull(), types.BoolValue(true), types.BoolValue(false)} {
		state := testServiceState(t, r, ServiceResourceModel{
			Id:                 types.StringValue("svc"),
			Name:               types.StringValue("svc"),
			DeletionProtection: in,
		})
		resp := fwresource.ReadResponse{State: state}
		r.Read(context.Background(), fwresource.ReadRequest{State: state}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
		}

		var got ServiceResourceModel
		if diags := resp.State.Get(context.Background(), &got); diags.HasError() {
			t.Fatalf("get state: %v", diags)
		}
		want := in
		if in.IsNull() {
			want = types.BoolValue(true)
		}
		if !got.DeletionProtection.Equal(want) {
			t.Errorf("deletion_protection %s after Read = %s, want %s", in, got.DeletionProtection, want)
		}
	}
}

func TestAccServiceResource(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")
	renamed := acctest.RandomWithPrefix("tf-acc")
	const addr = "waroom_service.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckServiceDestroy(t, name, renamed),
		Steps: []resource.TestStep{
			// Create and Read. deletion_protection defaults to true.
			{
				Config: testAccServiceResourceConfig(name, ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("deletion_protection"), knownvalue.Bool(true)),
				},
			},
			// ImportState
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Destroy is blocked while deletion_protection is true.
			{
				Config:      testAccServiceResourceConfig(name, ""),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Service Deletion Protected`),
			},
			// So is the replacement caused by a name change.
			{
				Config:      testAccServiceResourceConfig(renamed, "true"),
				ExpectError: regexp.MustCompile(`Service Deletion Protected`),
			},
			// deletion_protection is updated in place.
			{
				Config: testAccServiceResourceConfig(name, "false"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("deletion_protection"), knownvalue.Bool(false)),
				},
			},
			// Import sets deletion_protection to true regardless of the configuration.
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"deletion_protection"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d resources, want 1", len(states))
					}
					if got := states[0].Attributes["deletion_protection"]; got != "true" {
						return fmt.Errorf("imported deletion_protection = %q, want \"true\"", got)
					}
					return nil
				},
			},
			// Changing the name replaces the service once deletion_protection is false.
			{
				Config: testAccServiceResourceConfig(renamed, "false"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(renamed)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("name"), knownvalue.StringExact(renamed)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("deletion_protection"), knownvalue.Bool(false)),
				},
			},
		},
	})
}

// A service created by v0.1.0, which has no deletion_protection, gets true without a diff after the upgrade.
func TestAccServiceResource_upgradeFromV010(t *testing.T) {
	name := acctest.RandomWithPrefix("tf-acc")
	const addr = "waroom_service.test"

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckServiceDestroy(t, name),
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"waroom": {Source: "topotal/waroom", VersionConstraint: "0.1.0"},
				},
				Config: testAccServiceResourceConfig(name, ""),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccServiceResourceConfig(name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("deletion_protection"), knownvalue.Bool(true)),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   testAccServiceResourceConfig(name, "false"),
			},
		},
	})
}

// testAccCheckServiceDestroy checks that the services are deleted from Waroom.
func testAccCheckServiceDestroy(t *testing.T, names ...string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		services, err := testAccWaroomClient(t).Services.List(context.Background(), waroom.ListServicesParams{})
		if err != nil {
			return fmt.Errorf("list services: %w", err)
		}
		for _, svc := range services {
			for _, name := range names {
				if svc.Name == name {
					return fmt.Errorf("service %q still exists", name)
				}
			}
		}
		return nil
	}
}

// testAccServiceResourceConfig returns a waroom_service config. deletionProtection is the literal value
// of deletion_protection, or "" to leave it unset.
func testAccServiceResourceConfig(name, deletionProtection string) string {
	attr := ""
	if deletionProtection != "" {
		attr = "\n  deletion_protection = " + deletionProtection
	}
	return fmt.Sprintf(`
resource "waroom_service" "test" {
  name = %[1]q%[2]s
}
`, name, attr)
}
