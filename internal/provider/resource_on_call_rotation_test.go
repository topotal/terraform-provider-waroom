package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/topotal/waroom-client-go/waroom"
)

func TestValidateOnCallRotationShiftHandoffWday(t *testing.T) {
	cases := []struct {
		name     string
		interval types.Int64
		wday     types.Int64
		wantErr  bool
	}{
		{"default interval with wday", types.Int64Null(), types.Int64Value(1), false},
		{"default interval without wday", types.Int64Null(), types.Int64Null(), true},
		{"weekly with wday", types.Int64Value(7), types.Int64Value(0), false},
		{"biweekly without wday", types.Int64Value(14), types.Int64Null(), true},
		{"daily without wday", types.Int64Value(1), types.Int64Null(), false},
		{"every 3 days with wday", types.Int64Value(3), types.Int64Value(2), true},
		{"unknown interval", types.Int64Unknown(), types.Int64Null(), false},
		{"unknown wday", types.Int64Value(3), types.Int64Unknown(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := validateOnCallRotationShiftHandoffWday(tc.interval, tc.wday)
			if (got != "") != tc.wantErr {
				t.Errorf("validateOnCallRotationShiftHandoffWday(%v, %v) = %q, wantErr %v", tc.interval, tc.wday, got, tc.wantErr)
			}
		})
	}
}

func TestOnCallRotationStartedAt(t *testing.T) {
	const configured = "2026-01-08T00:30:00+09:00"
	normalized := time.Date(2026, 1, 5, 10, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	changed := normalized.AddDate(0, 0, 7)
	recorded := normalized.UTC()

	cases := []struct {
		name       string
		api        time.Time
		prior      types.String
		recorded   *time.Time
		afterWrite bool
		want       string
	}{
		{"after write keeps the planned value", normalized, types.StringValue(configured), nil, true, configured},
		{"read keeps the configured value while the API value is unchanged", normalized, types.StringValue(configured), &recorded, false, configured},
		{"read uses the API value when it changed outside Terraform", changed, types.StringValue(configured), &recorded, false, changed.Format(time.RFC3339)},
		{"read uses the API value when nothing was recorded", normalized, types.StringValue(configured), nil, false, "2026-01-05T10:00:00+09:00"},
		{"read keeps a value equal to the API value without a record", normalized, types.StringValue("2026-01-05T01:00:00Z"), nil, false, "2026-01-05T01:00:00Z"},
		{"no prior value (import)", normalized, types.StringNull(), nil, false, "2026-01-05T10:00:00+09:00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := onCallRotationStartedAt(tc.api, tc.prior, tc.recorded, tc.afterWrite); got != tc.want {
				t.Errorf("onCallRotationStartedAt() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAccOnCallRotationResource(t *testing.T) {
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", resource.EnvTfAcc)
	}
	testAccPreCheck(t)

	const res = "waroom_on_call_rotation.test"
	teamUUIDs := testAccOnCallTeamsWithoutRotations(t, 2)
	userSub := os.Getenv(onCallUserSubEnvName)
	if userSub == "" {
		t.Logf("%s is not set; participant_user_subs is tested only with an empty list", onCallUserSubEnvName)
	}

	rotationUUID := statecheck.CompareValue(compare.ValuesSame())
	replacedUUID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallRotationDestroy(t),
		Steps: []resource.TestStep{
			// timezone must be an IANA time zone name
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[0], `
  timezone           = "Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"
  shift_handoff_wday = 1`),
				ExpectError: regexp.MustCompile(`must be an IANA time zone name`),
			},
			// shift_handoff_wday must fit interval_days
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[0], `
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"`),
				ExpectError: regexp.MustCompile(`shift_handoff_wday is required`),
			},
			// started_at must be RFC 3339
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[0], `
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05 10:00"
  shift_handoff_time = "10:00"
  shift_handoff_wday = 1`),
				ExpectError: regexp.MustCompile(`started_at must be in RFC 3339 format`),
			},
			// Create a weekly rotation, whose started_at is already a handoff
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[0], `
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"
  shift_handoff_wday = 1
  time_slots = [
    { day_of_week = 3, start_time = "09:00", end_time = "18:00" },
    { day_of_week = 1, start_time = "22:00", end_time = "02:00" },
  ]`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(res, tfjsonpath.New("uuid"), knownvalue.NotNull()),
					statecheck.CompareValuePairs(res, tfjsonpath.New("id"), res, tfjsonpath.New("uuid"), compare.ValuesSame()),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("team_uuid"), knownvalue.StringExact(teamUUIDs[0])),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("timezone"), knownvalue.StringExact("Asia/Tokyo")),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("started_at"), knownvalue.StringExact("2026-01-05T10:00:00+09:00")),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("shift_handoff_time"), knownvalue.StringExact("10:00")),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("shift_handoff_wday"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("interval_days"), knownvalue.Int64Exact(7)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("participant_user_subs"), knownvalue.ListSizeExact(0)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("time_slots"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"day_of_week": knownvalue.Int64Exact(1),
							"start_time":  knownvalue.StringExact("22:00"),
							"end_time":    knownvalue.StringExact("02:00"),
						}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"day_of_week": knownvalue.Int64Exact(3),
							"start_time":  knownvalue.StringExact("09:00"),
							"end_time":    knownvalue.StringExact("18:00"),
						}),
					})),
					rotationUUID.AddStateValue(res, tfjsonpath.New("uuid")),
					replacedUUID.AddStateValue(res, tfjsonpath.New("uuid")),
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
				ImportStateId: "not-a-uuid",
				ExpectError:   regexp.MustCompile(`Invalid Import ID`),
			},
			// Update every attribute in place, with a started_at that Waroom adjusts
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[0], fmt.Sprintf(`
  timezone              = "America/New_York"
  started_at            = "2026-01-07T23:00:00-05:00"
  shift_handoff_time    = "09:30"
  interval_days         = 3
  participant_user_subs = %s
  time_slots = [
    { day_of_week = 5, start_time = "00:00", end_time = "23:59" },
  ]`, testAccOnCallTeamParticipants(userSub))),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(res, tfjsonpath.New("timezone"), knownvalue.StringExact("America/New_York")),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("started_at"), knownvalue.StringExact("2026-01-07T23:00:00-05:00")),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("shift_handoff_time"), knownvalue.StringExact("09:30")),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("shift_handoff_wday"), knownvalue.Null()),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("interval_days"), knownvalue.Int64Exact(3)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("participant_user_subs"), testAccOnCallTeamParticipantsCheck(userSub)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("time_slots"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"day_of_week": knownvalue.Int64Exact(5),
							"start_time":  knownvalue.StringExact("00:00"),
							"end_time":    knownvalue.StringExact("23:59"),
						}),
					})),
					// Updated in place, not recreated.
					rotationUUID.AddStateValue(res, tfjsonpath.New("uuid")),
				},
			},
			// Remove the participants and the time slots
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[0], `
  timezone           = "America/New_York"
  started_at         = "2026-01-07T23:00:00-05:00"
  shift_handoff_time = "09:30"
  interval_days      = 3`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(res, tfjsonpath.New("participant_user_subs"), knownvalue.ListSizeExact(0)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("time_slots"), knownvalue.SetSizeExact(0)),
					rotationUUID.AddStateValue(res, tfjsonpath.New("uuid")),
				},
			},
			// Changing team_uuid replaces the rotation
			{
				Config: testAccOnCallRotationResourceConfig(teamUUIDs[1], `
  timezone           = "America/New_York"
  started_at         = "2026-01-07T23:00:00-05:00"
  shift_handoff_time = "09:30"
  interval_days      = 3`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(res, tfjsonpath.New("team_uuid"), knownvalue.StringExact(teamUUIDs[1])),
					replacedUUID.AddStateValue(res, tfjsonpath.New("uuid")),
				},
			},
		},
	})
}

// Several rotations of one team are created in parallel, as Terraform does without depends_on.
func TestAccOnCallRotationResource_SameTeam(t *testing.T) {
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", resource.EnvTfAcc)
	}
	testAccPreCheck(t)

	teamUUID := testAccOnCallTeamsWithoutRotations(t, 1)[0]
	config := ""
	for i, tz := range []string{"Asia/Tokyo", "Europe/London", "America/New_York"} {
		config += fmt.Sprintf(`
resource "waroom_on_call_rotation" "test%d" {
  team_uuid          = %q
  timezone           = %q
  started_at         = "2026-01-05T10:00:00Z"
  shift_handoff_time = "10:00"
  interval_days      = 1
}
`, i, teamUUID, tz)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallRotationDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("waroom_on_call_rotation.test0", tfjsonpath.New("timezone"), knownvalue.StringExact("Asia/Tokyo")),
					statecheck.ExpectKnownValue("waroom_on_call_rotation.test1", tfjsonpath.New("timezone"), knownvalue.StringExact("Europe/London")),
					statecheck.ExpectKnownValue("waroom_on_call_rotation.test2", tfjsonpath.New("timezone"), knownvalue.StringExact("America/New_York")),
				},
			},
		},
	})
}

// testAccOnCallTeamsWithoutRotations creates n on-call teams with no rotations through the API and
// deletes them when the test finishes. t.Cleanup runs after resource.Test has destroyed the rotations.
func testAccOnCallTeamsWithoutRotations(t *testing.T, n int) []string {
	t.Helper()
	client := testAccWaroomClient(t)

	ids := make([]string, 0, n)
	for range n {
		team, err := client.OnCallTeams.Create(context.Background(), waroom.CreateOnCallTeamReq{
			Name:  acctest.RandomWithPrefix("tf-acc"),
			Color: "1E90FF",
		})
		if err != nil {
			t.Fatalf("create on-call team: %s", err)
		}
		id := team.UUID
		t.Cleanup(func() {
			err := client.OnCallTeams.Delete(context.Background(), waroom.DeleteOnCallTeamParams{UUID: id})
			var apiErr *waroom.APIError
			if err != nil && (!errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound) {
				t.Errorf("delete on-call team %s: %s", id, err)
			}
		})
		ids = append(ids, id.String())
	}
	return ids
}

func testAccCheckOnCallRotationDestroy(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccWaroomClient(t)
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "waroom_on_call_rotation" {
				continue
			}
			id, err := uuid.Parse(rs.Primary.Attributes["uuid"])
			if err != nil {
				return err
			}
			_, err = client.OnCallRotations.Get(context.Background(), waroom.GetOnCallRotationParams{UUID: id})
			var apiErr *waroom.APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
				continue
			}
			if err != nil {
				return fmt.Errorf("get on-call rotation %s: %w", id, err)
			}
			return fmt.Errorf("on-call rotation %s still exists", id)
		}
		return nil
	}
}

func testAccOnCallRotationResourceConfig(teamUUID, attrs string) string {
	return fmt.Sprintf(`
resource "waroom_on_call_rotation" "test" {
  team_uuid = %q
%s
}
`, teamUUID, strings.TrimPrefix(attrs, "\n"))
}
