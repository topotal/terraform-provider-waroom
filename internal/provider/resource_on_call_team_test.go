package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/topotal/waroom-client-go/waroom"
)

// E2E_WAROOM_ON_CALL_USER_SUB is the sub of an existing user with a verified phone number.
// Only such users can join a rotation, and there is no API to verify one, so the participant
// checks run only when it is set.
const onCallUserSubEnvName = "E2E_WAROOM_ON_CALL_USER_SUB"

func TestAccOnCallTeamResource(t *testing.T) {
	const res = "waroom_on_call_team.test"
	name := acctest.RandomWithPrefix("tf-acc")
	updatedName := name + "-updated"

	teamUUID := statecheck.CompareValue(compare.ValuesSame())

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallTeamDestroy(t),
		Steps: []resource.TestStep{
			// Create a team with a rotation
			{
				Config: testAccOnCallTeamResourceConfig(name, "1E90FF", true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(res, tfjsonpath.New("uuid"), knownvalue.NotNull()),
					statecheck.CompareValuePairs(res, tfjsonpath.New("id"), res, tfjsonpath.New("uuid"), compare.ValuesSame()),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("color"), knownvalue.StringExact("1E90FF")),
					teamUUID.AddStateValue(res, tfjsonpath.New("uuid")),
				},
			},
			// Import
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Import with a non-canonical UUID, which is normalized
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return strings.ToUpper(s.RootModule().Resources[res].Primary.Attributes["uuid"]), nil
				},
			},
			// Import with an ID that is not a UUID
			{
				ResourceName:  res,
				ImportState:   true,
				ImportStateId: name,
				ExpectError:   regexp.MustCompile(`Invalid Import ID`),
			},
			// Update the team: its rotation is kept
			{
				Config: testAccOnCallTeamResourceConfig(updatedName, "FF8C00", true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(res, tfjsonpath.New("name"), knownvalue.StringExact(updatedName)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("color"), knownvalue.StringExact("FF8C00")),
					teamUUID.AddStateValue(res, tfjsonpath.New("uuid")),
				},
				Check: testAccCheckOnCallTeamRotationCount(t, res, 1),
			},
		},
	})
}

// State from v0.1.x, which had rotations in the team, is read without them and without a diff,
// and the team's rotations are kept.
func TestAccOnCallTeamResource_UpgradeFromV01(t *testing.T) {
	const res = "waroom_on_call_team.test"
	name := acctest.RandomWithPrefix("tf-acc")

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckOnCallTeamDestroy(t),
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"waroom": {Source: "topotal/waroom", VersionConstraint: "0.1.2"},
				},
				Config: fmt.Sprintf(`
resource "waroom_on_call_team" "test" {
  name  = %q
  color = "1E90FF"
  rotations = [{
    timezone           = "Asia/Tokyo"
    started_at         = "2026-01-05T10:00:00+09:00"
    shift_handoff_time = "10:00"
    shift_handoff_wday = 1
  }]
}
`, name),
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config: fmt.Sprintf(`
resource "waroom_on_call_team" "test" {
  name  = %q
  color = "1E90FF"
}
`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckOnCallTeamRotationCount(t, res, 1),
			},
		},
	})
}

// testAccCheckOnCallTeamRotationCount checks the number of rotations the team has in Waroom.
func testAccCheckOnCallTeamRotationCount(t *testing.T, res string, want int) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := uuid.Parse(s.RootModule().Resources[res].Primary.Attributes["uuid"])
		if err != nil {
			return err
		}
		team, err := testAccWaroomClient(t).OnCallTeams.Get(context.Background(), waroom.GetOnCallTeamParams{UUID: id})
		if err != nil {
			return fmt.Errorf("get on-call team: %w", err)
		}
		if got := len(team.Rotations); got != want {
			return fmt.Errorf("the team has %d rotations, want %d", got, want)
		}
		return nil
	}
}

func testAccOnCallTeamParticipants(userSub string) string {
	if userSub == "" {
		return "[]"
	}
	return fmt.Sprintf("[%q]", userSub)
}

func testAccOnCallTeamParticipantsCheck(userSub string) knownvalue.Check {
	if userSub == "" {
		return knownvalue.ListSizeExact(0)
	}
	return knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact(userSub)})
}

func testAccCheckOnCallTeamDestroy(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccWaroomClient(t)
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "waroom_on_call_team" {
				continue
			}
			id, err := uuid.Parse(rs.Primary.Attributes["uuid"])
			if err != nil {
				return err
			}
			_, err = client.OnCallTeams.Get(context.Background(), waroom.GetOnCallTeamParams{UUID: id})
			var apiErr *waroom.APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
				continue
			}
			if err != nil {
				return fmt.Errorf("get on-call team %s: %w", id, err)
			}
			return fmt.Errorf("on-call team %s still exists", id)
		}
		return nil
	}
}

func testAccOnCallTeamResourceConfig(name, color string, withRotation bool) string {
	config := fmt.Sprintf(`
resource "waroom_on_call_team" "test" {
  name  = %q
  color = %q
}
`, name, color)
	if withRotation {
		config += `
resource "waroom_on_call_rotation" "test" {
  team_uuid          = waroom_on_call_team.test.uuid
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"
  shift_handoff_wday = 1
}
`
	}
	return config
}
