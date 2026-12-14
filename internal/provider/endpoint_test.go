package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestResolveEndpoint(t *testing.T) {
	tests := []struct {
		name       string
		configured types.String
		env        string
		want       string
	}{
		{
			name:       "attribute wins over env",
			configured: types.StringValue("https://api.example.test"),
			env:        "https://env.example.test",
			want:       "https://api.example.test",
		},
		{
			name:       "env when attribute is null",
			configured: types.StringNull(),
			env:        "https://env.example.test",
			want:       "https://env.example.test",
		},
		{
			name:       "env when attribute is empty",
			configured: types.StringValue(""),
			env:        "https://env.example.test",
			want:       "https://env.example.test",
		},
		{
			name:       "default when neither is set",
			configured: types.StringNull(),
			env:        "",
			want:       "https://api.app.waroom.com",
		},
		{
			name:       "empty when attribute is unknown so that Configure reports it",
			configured: types.StringUnknown(),
			env:        "https://env.example.test",
			want:       "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveEndpoint(tt.configured, tt.env); got != tt.want {
				t.Errorf("resolveEndpoint() = %q, want %q", got, tt.want)
			}
		})
	}
}
