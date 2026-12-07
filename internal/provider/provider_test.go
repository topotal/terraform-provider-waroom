package provider

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/topotal/waroom-client-go/waroom"

	"github.com/topotal/terraform-provider-waroom/internal/utils"
	"github.com/topotal/terraform-provider-waroom/internal/uuidtypes"
)

// testAccProtoV6ProviderFactories is used to instantiate a provider during acceptance testing.
// The factory function is called for each Terraform CLI command to create a provider
// server that the CLI can connect to and interact with.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"waroom": providerserver.NewProtocol6WithError(New("test")()),
}

// testAccPreCheck validates that the environment variables required for acceptance testing are set.
func testAccPreCheck(t *testing.T) {
	for _, name := range []string{utils.WaroomAPIKeyEnvName, utils.WaroomAPIEndPointEnvName} {
		if os.Getenv(name) == "" {
			t.Fatalf("%s must be set for acceptance tests", name)
		}
	}
}

// testAccServices creates n services named "tf-acc-*" and deletes them when the test finishes.
// t.Cleanup runs after resource.Test has destroyed the resources in the test's configuration,
// so the services no longer have on-call triggers or other resources that would block the deletion.
func testAccServices(t *testing.T, n int) []string {
	t.Helper()
	client := testAccWaroomClient(t)

	names := make([]string, 0, n)
	for range n {
		svc, err := client.Services.Create(context.Background(), waroom.CreateServiceReq{Name: acctest.RandomWithPrefix("tf-acc")})
		if err != nil {
			t.Fatalf("create service: %s", err)
		}
		testAccDeleteServiceOnCleanup(t, client, svc.Name)
		names = append(names, svc.Name)
	}
	return names
}

// testAccDeleteServiceOnCleanup deletes the service when the test finishes. A missing service is not an error.
func testAccDeleteServiceOnCleanup(t *testing.T, client *waroom.Client, name string) {
	t.Helper()
	t.Cleanup(func() {
		err := client.Services.Delete(context.Background(), waroom.DeleteServiceParams{Name: name})
		var apiErr *waroom.APIError
		if err != nil && (!errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound) {
			t.Errorf("delete service %q: %s", name, err)
		}
	})
}

// testUUIDValue returns a known UUID value holding s as is, without parsing it.
func testUUIDValue(s string) uuidtypes.UUID {
	return uuidtypes.UUID{StringValue: types.StringValue(s)}
}
