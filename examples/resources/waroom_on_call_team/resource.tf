resource "waroom_on_call_team" "example" {
  name  = "SRE"
  color = "1E90FF" # hex format (without #)
}

# The rotations of the team are separate resources. See waroom_on_call_rotation and
# waroom_on_call_team_rotation_order.
resource "waroom_on_call_rotation" "example" {
  team_uuid          = waroom_on_call_team.example.uuid
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"
  shift_handoff_wday = 1 # Monday
}
