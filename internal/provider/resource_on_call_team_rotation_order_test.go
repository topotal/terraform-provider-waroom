package provider

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/topotal/waroom-client-go/waroom"
)

var (
	testRotA = uuid.MustParse("00000000-0000-4000-8000-00000000000a")
	testRotB = uuid.MustParse("00000000-0000-4000-8000-00000000000b")
	testRotC = uuid.MustParse("00000000-0000-4000-8000-00000000000c")
	testRotD = uuid.MustParse("00000000-0000-4000-8000-00000000000d")
)

func TestOnCallRotationFullOrder(t *testing.T) {
	cases := []struct {
		name    string
		listed  []uuid.UUID
		current []uuid.UUID
		want    []uuid.UUID
	}{
		{"every rotation listed", []uuid.UUID{testRotC, testRotA, testRotB}, []uuid.UUID{testRotA, testRotB, testRotC}, []uuid.UUID{testRotC, testRotA, testRotB}},
		{"unlisted rotations go last in their current order", []uuid.UUID{testRotC}, []uuid.UUID{testRotB, testRotA, testRotC}, []uuid.UUID{testRotC, testRotB, testRotA}},
		{"a listed rotation the team does not have is sent for the API to report", []uuid.UUID{testRotD, testRotA}, []uuid.UUID{testRotA}, []uuid.UUID{testRotD, testRotA}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := onCallRotationFullOrder(tc.listed, tc.current); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("onCallRotationFullOrder() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOnCallRotationOrderForState(t *testing.T) {
	cases := []struct {
		name    string
		current []uuid.UUID
		listed  []uuid.UUID
		want    []uuid.UUID
	}{
		{"after import, the whole order", []uuid.UUID{testRotA, testRotB}, nil, []uuid.UUID{testRotA, testRotB}},
		{"unchanged", []uuid.UUID{testRotA, testRotB}, []uuid.UUID{testRotA, testRotB}, []uuid.UUID{testRotA, testRotB}},
		{"unlisted rotations after the listed ones are left out", []uuid.UUID{testRotA, testRotB, testRotC}, []uuid.UUID{testRotA, testRotB}, []uuid.UUID{testRotA, testRotB}},
		{"an unlisted rotation in front shows as a change", []uuid.UUID{testRotC, testRotA, testRotB}, []uuid.UUID{testRotA, testRotB}, []uuid.UUID{testRotC, testRotA, testRotB}},
		{"a reorder shows as a change", []uuid.UUID{testRotB, testRotA}, []uuid.UUID{testRotA, testRotB}, []uuid.UUID{testRotB, testRotA}},
		{"a deleted rotation is left out", []uuid.UUID{testRotA}, []uuid.UUID{testRotA, testRotB}, []uuid.UUID{testRotA}},
		{"no listed rotation left", []uuid.UUID{testRotC}, []uuid.UUID{testRotA}, []uuid.UUID{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := onCallRotationOrderForState(tc.current, tc.listed); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("onCallRotationOrderForState() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAccOnCallTeamRotationOrderResource(t *testing.T) {
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", resource.EnvTfAcc)
	}
	testAccPreCheck(t)

	const res = "waroom_on_call_team_rotation_order.test"
	teamUUID := testAccOnCallTeamsWithoutRotations(t, 1)[0]
	rotUUIDs := func(names ...string) string {
		refs := make([]string, len(names))
		for i, n := range names {
			refs[i] = "waroom_on_call_rotation." + n + ".uuid"
		}
		return "[" + strings.Join(refs, ", ") + "]"
	}
	sameAs := func(names ...string) []statecheck.StateCheck {
		checks := []statecheck.StateCheck{
			statecheck.ExpectKnownValue(res, tfjsonpath.New("rotation_uuids"), knownvalue.ListSizeExact(len(names))),
		}
		for i, n := range names {
			checks = append(checks, statecheck.CompareValuePairs(
				res, tfjsonpath.New("rotation_uuids").AtSliceIndex(i),
				"waroom_on_call_rotation."+n, tfjsonpath.New("uuid"),
				compare.ValuesSame()))
		}
		return checks
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Order three rotations
			{
				Config: testAccOnCallTeamRotationOrderConfig(teamUUID, []string{"a", "b", "c"}, rotUUIDs("c", "a", "b")),
				ConfigStateChecks: append(sameAs("c", "a", "b"),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("team_uuid"), knownvalue.StringExact(teamUUID)),
					statecheck.ExpectKnownValue(res, tfjsonpath.New("id"), knownvalue.StringExact(teamUUID)),
				),
				Check: testAccCheckOnCallTeamRotationOrder(t, teamUUID, []string{"c", "a", "b"}),
			},
			// Import
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Import with an ID that is not a UUID
			{
				ResourceName:  res,
				ImportState:   true,
				ImportStateId: "not-a-uuid",
				ExpectError:   regexp.MustCompile(`Invalid Import ID`),
			},
			// Reorder
			{
				Config:            testAccOnCallTeamRotationOrderConfig(teamUUID, []string{"a", "b", "c"}, rotUUIDs("b", "c", "a")),
				ConfigStateChecks: sameAs("b", "c", "a"),
				Check:             testAccCheckOnCallTeamRotationOrder(t, teamUUID, []string{"b", "c", "a"}),
			},
			// Remove a rotation from the configuration and the order in one apply: the order is updated
			// before the rotation is destroyed, while the rotation still exists.
			{
				Config:            testAccOnCallTeamRotationOrderConfig(teamUUID, []string{"b", "c"}, rotUUIDs("c", "b")),
				ConfigStateChecks: sameAs("c", "b"),
				Check:             testAccCheckOnCallTeamRotationOrder(t, teamUUID, []string{"c", "b"}),
			},
			// Add a rotation without listing it: it is placed last and causes no diff
			{
				Config:            testAccOnCallTeamRotationOrderConfig(teamUUID, []string{"b", "c", "d"}, rotUUIDs("c", "b")),
				ConfigStateChecks: sameAs("c", "b"),
				Check:             testAccCheckOnCallTeamRotationOrder(t, teamUUID, []string{"c", "b", "d"}),
			},
		},
	})
}

// testAccCheckOnCallTeamRotationOrder checks the team's order in Waroom against the named rotations in the state.
func testAccCheckOnCallTeamRotationOrder(t *testing.T, teamUUID string, names []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		want := make([]uuid.UUID, len(names))
		for i, n := range names {
			rs, ok := s.RootModule().Resources["waroom_on_call_rotation."+n]
			if !ok {
				return fmt.Errorf("waroom_on_call_rotation.%s not found in state", n)
			}
			want[i] = uuid.MustParse(rs.Primary.Attributes["uuid"])
		}
		team, err := testAccWaroomClient(t).OnCallTeams.Get(context.Background(), waroom.GetOnCallTeamParams{UUID: uuid.MustParse(teamUUID)})
		if err != nil {
			return fmt.Errorf("get on-call team: %w", err)
		}
		if got := onCallTeamRotationUUIDs(team); !reflect.DeepEqual(got, want) {
			return fmt.Errorf("rotation order = %v, want %v", got, want)
		}
		return nil
	}
}

func testAccOnCallTeamRotationOrderConfig(teamUUID string, rotations []string, order string) string {
	var b strings.Builder
	for _, name := range rotations {
		fmt.Fprintf(&b, `
resource "waroom_on_call_rotation" %q {
  team_uuid          = %q
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"
  interval_days      = 1
}
`, name, teamUUID)
	}
	fmt.Fprintf(&b, `
resource "waroom_on_call_team_rotation_order" "test" {
  team_uuid      = %q
  rotation_uuids = %s
}
`, teamUUID, order)
	return b.String()
}
