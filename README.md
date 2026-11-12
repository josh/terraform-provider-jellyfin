# terraform-provider-jellyfin

Terraform provider for managing a Jellyfin server's configuration through its HTTP API: server settings, plugin settings, libraries, users and API keys.

## Usage

```terraform
provider "jellyfin" {
  base_url = "http://jellyfin.example.com:8096"
  username = "admin"
  password = var.jellyfin_admin_password
}

resource "jellyfin_configuration" "system" {
  values = {
    ServerName            = "Media"
    EnableMetrics         = true
    QuickConnectAvailable = false
  }
}

resource "jellyfin_configuration" "encoding" {
  key = "encoding"
  values = {
    HardwareAccelerationType = "vaapi"
    HardwareDecodingCodecs   = ["h264", "hevc"]
  }
}

resource "jellyfin_plugin_configuration" "tmdb" {
  name = "TMDb"
  values = {
    TmdbApiKey = var.tmdb_api_key
    PosterSize = "w780"
  }
}

resource "jellyfin_configuration" "plugin_repositories" {
  values = {
    PluginRepositories = [
      { Name = "Jellyfin Stable", Url = "https://repo.jellyfin.org/files/plugin/manifest.json", Enabled = true },
    ]
  }
}

resource "jellyfin_plugin" "trakt" {
  name       = "Trakt"
  depends_on = [jellyfin_configuration.plugin_repositories]
}

resource "jellyfin_library" "movies" {
  name            = "Movies"
  collection_type = "movies"
  paths           = ["/media/movies"]
  library_options = {
    EnableRealtimeMonitor = true
  }
}

resource "jellyfin_user" "guest" {
  name     = "guest"
  password = var.guest_password
  policy = {
    EnableContentDeletion = false
  }
}

resource "jellyfin_api_key" "automation" {
  app = "automation"
}

output "automation_token" {
  value     = jellyfin_api_key.automation.token
  sensitive = true
}
```

The provider signs in with `username` and `password` when they're set. Otherwise it uses `api_key`.

`values`, `library_options` and `policy` take plain objects using Jellyfin's own setting names. They're partial: on write they're merged key by key over what the server currently holds, and on read only those keys are compared. Settings you don't mention stay as Jellyfin has them. A sensitive value, like `TmdbApiKey` above, stays hidden in plans on its own without hiding the rest of the object.

`jellyfin_plugin` installs a plugin from the server's configured repositories, which are part of its system configuration as `PluginRepositories`. A plugin that's already installed is adopted as-is. Jellyfin only activates installs and removals after a restart, so each change restarts the server and waits for it to come back, one plugin at a time. Without `version`, the newest compatible version is installed and later updates from Jellyfin's own "Update Plugins" task aren't treated as drift. Set `version` to pin one. Plugins bundled with the server can't be managed this way.

`jellyfin_configuration` without a `key` manages `/System/Configuration`, and with a `key` it manages that named section. Destroying a `jellyfin_configuration` or `jellyfin_plugin_configuration` only removes it from state. Destroying a library, user or API key deletes it from the server.

Import a library by name, a plugin configuration by plugin name, and a configuration by its key, or `system` for the main one.
