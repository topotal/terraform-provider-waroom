---
page_title: "Upgrading to v0.2"
subcategory: ""
description: |-
  Move the rotations of waroom_on_call_team to waroom_on_call_rotation.
---

# Upgrading to v0.2

In v0.2, `waroom_on_call_team` no longer has `rotations`. Each rotation is a `waroom_on_call_rotation`, and the
order of a team's rotations is a `waroom_on_call_team_rotation_order`.

Upgrading does not change anything in Waroom: the team keeps its rotations, and `waroom_on_call_team` no longer
creates, updates or deletes them. Until you import them, they are simply not managed by Terraform.

## 1. Note the UUIDs of the rotations

Before upgrading, note the UUID of each rotation, in order:

```shell
terraform state show waroom_on_call_team.example
```

The UUIDs are in `rotations[*].uuid`.

## 2. Upgrade the provider

```terraform
terraform {
  required_providers {
    waroom = {
      source  = "topotal/waroom"
      version = "~> 0.2.0"
    }
  }
}
```

```shell
terraform init -upgrade
```

## 3. Move the rotations out of the team

Remove `rotations` from the team, and declare each rotation with the same attributes plus `team_uuid`.
Import them with `import` blocks so that Terraform takes over the existing rotations instead of creating new ones.

Before:

```terraform
resource "waroom_on_call_team" "example" {
  name  = "SRE"
  color = "1E90FF"

  rotations = [
    {
      timezone           = "Asia/Tokyo"
      started_at         = "2026-01-05T10:00:00+09:00"
      shift_handoff_time = "10:00"
      shift_handoff_wday = 1
    },
    {
      timezone           = "Asia/Tokyo"
      started_at         = "2026-01-05T18:00:00+09:00"
      shift_handoff_time = "18:00"
      interval_days      = 1
    },
  ]
}
```

After:

```terraform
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
}

resource "waroom_on_call_rotation" "off_hours" {
  team_uuid          = waroom_on_call_team.example.uuid
  timezone           = "Asia/Tokyo"
  started_at         = "2026-01-05T18:00:00+09:00"
  shift_handoff_time = "18:00"
  interval_days      = 1
}

# Needed only when the team has more than one rotation.
resource "waroom_on_call_team_rotation_order" "example" {
  team_uuid = waroom_on_call_team.example.uuid
  rotation_uuids = [
    waroom_on_call_rotation.weekdays.uuid,
    waroom_on_call_rotation.off_hours.uuid,
  ]
}

import {
  to = waroom_on_call_rotation.weekdays
  id = "<uuid of rotations[0]>"
}

import {
  to = waroom_on_call_rotation.off_hours
  id = "<uuid of rotations[1]>"
}

import {
  to = waroom_on_call_team_rotation_order.example
  id = "<uuid of the team>"
}
```

## 4. Plan and apply

```shell
terraform plan
```

The plan should show only the imports. Two kinds of change can also appear, and both are harmless:

- `started_at` of an imported rotation: Waroom adjusts `started_at` to a shift handoff, so after import the state has
  the adjusted value. When your configured value is not exactly a handoff, the plan updates it back to the
  configured value, and Waroom adjusts it to the same handoff again. To avoid it, set `started_at` to the value
  shown after the import.
- `rotation_uuids` of the order, if the list in your configuration differs from the current order in Waroom.

After `terraform apply`, the `import` blocks can be removed.
