resource "waroom_on_call_team" "example" {
  name  = "SRE"
  color = "1E90FF"
}

resource "waroom_on_call_rotation" "weekdays" {
  team_uuid          = waroom_on_call_team.example.uuid
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T10:00:00+09:00"
  shift_handoff_time = "10:00"
  shift_handoff_wday = 1
  time_slots = [
    for day in [1, 2, 3, 4, 5] : { day_of_week = day, start_time = "09:00", end_time = "18:00" }
  ]
}

resource "waroom_on_call_rotation" "off_hours" {
  team_uuid          = waroom_on_call_team.example.uuid
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T18:00:00+09:00"
  shift_handoff_time = "18:00"
  interval_days      = 1
}

# The weekday rotation takes priority where the two overlap (09:00-18:00 on weekdays).
resource "waroom_on_call_team_rotation_order" "example" {
  team_uuid = waroom_on_call_team.example.uuid
  rotation_uuids = [
    waroom_on_call_rotation.weekdays.uuid,
    waroom_on_call_rotation.off_hours.uuid,
  ]
}
