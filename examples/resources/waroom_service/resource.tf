resource "waroom_service" "example" {
  name = "my-service"

  # Defaults to true. Set to false and apply before destroying or renaming the service.
  # Deleting a service also deletes its incidents and other resources.
  deletion_protection = true
}
