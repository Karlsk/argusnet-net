package provider_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"gitlab.com/pml/network-digital-twin/internal/provider"
)

func TestProviderTypes(t *testing.T) {
	assert.Equal(t, provider.ProviderType("kafka"), provider.ProviderTypeKafka)
	assert.Equal(t, provider.ProviderCategory("alert"), provider.CategoryAlert)
	assert.Equal(t, provider.ProviderCategory("topology"), provider.CategoryTopology)
}
