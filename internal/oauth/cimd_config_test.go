package oauth

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSettingsFromEnvEnablesClientIDMetadataDocuments(t *testing.T) {
	setGoogleEnv(t)
	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)
	require.True(t, settings.Server.EnableClientIDMetadataDocuments)

	t.Setenv(envClientIDMetadataDocuments, "false")
	settings, err = SettingsFromEnv(discardLogger)
	require.NoError(t, err)
	require.False(t, settings.Server.EnableClientIDMetadataDocuments)
}
