package test

import (
	"expo-open-ota/internal/services"
	"github.com/stretchr/testify/assert"
	"os"
	"testing"
)

func TestStaticChannelMappingFlow(t *testing.T) {
	teardown := setup(t)
	defer teardown()

	os.Setenv("CHANNEL_MAPPING_MODE", "static")
	os.Setenv("CHANNEL_BRANCH_MAPPINGS_JSON", `[{"channelName":"staging","branchName":"branch-1"},{"channelName":"production","branchName":"branch-2"}]`)
	os.Setenv("EXPO_OWNER_USERNAME", "test_username")
	os.Unsetenv("EXPO_ACCESS_TOKEN")
	os.Unsetenv("EXPO_APP_ID")

	channels, err := services.FetchExpoChannels()
	assert.NoError(t, err)
	assert.Len(t, channels, 2)
	assert.Equal(t, "staging", channels[0].Name)
	assert.Equal(t, "branch-1", channels[0].BranchId)

	branchMap, err := services.FetchExpoChannelMapping("production")
	assert.NoError(t, err)
	assert.NotNil(t, branchMap)
	assert.Equal(t, "branch-2", branchMap.BranchName)

	branches, err := services.FetchExpoBranches()
	assert.NoError(t, err)
	assert.Equal(t, []string{"branch-1", "branch-2"}, branches)

	branchMappings, err := services.FetchExpoBranchesMapping()
	assert.NoError(t, err)
	assert.Len(t, branchMappings, 2)
	assert.Equal(t, "branch-1", branchMappings[0].BranchName)
	assert.Equal(t, "staging", *branchMappings[0].ChannelName)

	selfOwner := services.FetchSelfExpoUsername()
	assert.Equal(t, "test_username", selfOwner)
}

func TestStaticChannelMappingUpdateRejected(t *testing.T) {
	teardown := setup(t)
	defer teardown()

	os.Setenv("CHANNEL_MAPPING_MODE", "static")
	os.Setenv("CHANNEL_BRANCH_MAPPINGS_JSON", `[{"channelName":"staging","branchName":"branch-1"}]`)
	os.Setenv("EXPO_OWNER_USERNAME", "test_username")
	os.Unsetenv("EXPO_ACCESS_TOKEN")
	os.Unsetenv("EXPO_APP_ID")

	err := services.UpdateChannelBranchMapping("staging", "branch-2")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "disabled in static channel mapping mode")
}
