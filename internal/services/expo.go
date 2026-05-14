package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"expo-open-ota/config"
	cache2 "expo-open-ota/internal/cache"
	"expo-open-ota/internal/types"
	"expo-open-ota/internal/version"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

type ExpoUserAccount struct {
	Id       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

type ExpoChannelMapping struct {
	Id         string `json:"id"`
	BranchName string `json:"branchName"`
}

type ExpoBranchMapping struct {
	BranchName  string  `json:"branchName"`
	BranchId    string  `json:"branchId"`
	ChannelName *string `json:"channelName"`
}

type ExpoChannel struct {
	Id       string `json:"id"`
	Name     string `json:"name"`
	BranchId string `json:"branchId"`
}

type BranchMapping struct {
	Version int `json:"version"`
	Data    []struct {
		BranchId           string          `json:"branchId"`
		BranchMappingLogic json.RawMessage `json:"branchMappingLogic"`
	} `json:"data"`
}

type StaticChannelBranchMapping struct {
	ChannelName string `json:"channelName"`
	BranchName  string `json:"branchName"`
}

func IsStaticChannelMappingMode() bool {
	return config.GetEnv("CHANNEL_MAPPING_MODE") == "static"
}

func GetStaticChannelBranchMappings() ([]StaticChannelBranchMapping, error) {
	raw := config.GetEnv("CHANNEL_BRANCH_MAPPINGS_JSON")
	var mappings []StaticChannelBranchMapping
	if raw == "" {
		return nil, errors.New("CHANNEL_BRANCH_MAPPINGS_JSON not set")
	}
	if err := json.Unmarshal([]byte(raw), &mappings); err != nil {
		return nil, err
	}
	return mappings, nil
}

func ValidateExpoAuth(expoAuth types.ExpoAuth) (*ExpoUserAccount, error) {
	if expoAuth.Token == nil && expoAuth.SessionSecret == nil {
		return nil, errors.New("no valid Expo auth provided")
	}
	expoAccount, err := FetchExpoUserAccountInformations(expoAuth)
	if err != nil {
		return nil, err
	}
	if expoAccount == nil {
		return nil, errors.New("no expo account found")
	}
	if !IsAuthorizedExpoPublisher(expoAccount.Username) {
		return nil, errors.New("expo account does not match self expo username")
	}
	return expoAccount, nil
}

func IsAuthorizedExpoPublisher(username string) bool {
	authorized := make(map[string]struct{})

	selfExpoUsername := FetchSelfExpoUsername()
	if selfExpoUsername != "" {
		authorized[selfExpoUsername] = struct{}{}
	}

	for _, candidate := range strings.Split(config.GetEnv("EXPO_ALLOWED_PUBLISHER_USERNAMES"), ",") {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			continue
		}
		authorized[trimmed] = struct{}{}
	}

	_, ok := authorized[username]
	return ok
}

func GetExpoAccessToken() string {
	return config.GetEnv("EXPO_ACCESS_TOKEN")
}

func GetExpoAppId() string {
	return config.GetEnv("EXPO_APP_ID")
}

func SetAuthHeaders(expoAuth types.ExpoAuth, req *http.Request) {
	if expoAuth.Token != nil {
		req.Header.Set("Authorization", "Bearer "+*expoAuth.Token)
	}
	if expoAuth.SessionSecret != nil {
		req.Header.Set("expo-session", *expoAuth.SessionSecret)
	}
}

func makeGraphQLRequest(ctx context.Context, query string, variables map[string]interface{}, expoAuth types.ExpoAuth, result interface{}, headers map[string]string) error {
	requestBody := map[string]interface{}{
		"query":     query,
		"variables": variables,
	}

	bodyBytes, err := json.Marshal(requestBody)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.expo.dev/graphql", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	SetAuthHeaders(expoAuth, req)
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Read error message in response body
		responseBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return errors.New("GraphQL request failed with status: " + resp.Status + " and unable to read response body")
		}
		return errors.New("GraphQL request failed with status: " + resp.Status + " message: " + string(responseBody))
	}

	return json.NewDecoder(resp.Body).Decode(result)
}

func FetchExpoChannels() ([]ExpoChannel, error) {
	if IsStaticChannelMappingMode() {
		mappings, err := GetStaticChannelBranchMappings()
		if err != nil {
			return nil, err
		}
		channels := make([]ExpoChannel, 0, len(mappings))
		for _, mapping := range mappings {
			channels = append(channels, ExpoChannel{
				Id:       mapping.ChannelName,
				Name:     mapping.ChannelName,
				BranchId: mapping.BranchName,
			})
		}
		return channels, nil
	}
	query := `
		query FetchAppChannel($appId: String!) {
			app {
				byId(appId: $appId) {
					id
					updateChannels(offset: 0, limit: 10000) {
						id
						name
					}
				}
			}
		}
	`
	appId := GetExpoAppId()
	expoToken := GetExpoAccessToken()
	variables := map[string]interface{}{
		"appId": appId,
	}
	var resp struct {
		Data struct {
			App struct {
				ById struct {
					UpdateChannels []ExpoChannel `json:"updateChannels"`
				} `json:"byId"`
			} `json:"app"`
		} `json:"data"`
	}
	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "FetchExpoChannels"
	}
	ctx := context.Background()
	if err := makeGraphQLRequest(ctx, query, variables, types.ExpoAuth{
		Token: &expoToken,
	}, &resp, headers); err != nil {
		return nil, err
	}
	return resp.Data.App.ById.UpdateChannels, nil
}

func UpdateChannelBranchMapping(channelName, branchId string) error {
	if IsStaticChannelMappingMode() {
		return errors.New("channel mapping updates are disabled in static channel mapping mode")
	}
	fmt.Println("Updating channel branch mapping for channel:", channelName, "to branch:", branchId)
	query := `
		mutation UpdateChannelBranchMapping($channelId: ID!, $branchMapping: String!) {
			updateChannel {
				editUpdateChannel(channelId: $channelId, branchMapping: $branchMapping) {
					id
				}
			}
		}
	`
	branchMapping := BranchMapping{
		Version: 0,
		Data: []struct {
			BranchId           string          `json:"branchId"`
			BranchMappingLogic json.RawMessage `json:"branchMappingLogic"`
		}{
			{
				BranchId:           branchId,
				BranchMappingLogic: json.RawMessage(`"true"`),
			},
		},
	}

	branchMappingBytes, err := json.Marshal(branchMapping)
	if err != nil {
		return err
	}

	variables := map[string]interface{}{
		"channelId":     channelName,
		"branchMapping": string(branchMappingBytes),
	}

	token := GetExpoAccessToken()
	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "UpdateChannelBranchMapping"
	}
	ctx := context.Background()
	resp := struct{}{}
	return makeGraphQLRequest(ctx, query, variables, types.ExpoAuth{
		Token: &token,
	}, &resp, headers)
}

func FetchExpoBranches() ([]string, error) {
	if IsStaticChannelMappingMode() {
		mappings, err := GetStaticChannelBranchMappings()
		if err != nil {
			return nil, err
		}
		branches := make([]string, 0, len(mappings))
		seen := make(map[string]struct{}, len(mappings))
		for _, mapping := range mappings {
			if _, exists := seen[mapping.BranchName]; exists {
				continue
			}
			seen[mapping.BranchName] = struct{}{}
			branches = append(branches, mapping.BranchName)
		}
		return branches, nil
	}
	query := `
		query FetchAppChannel($appId: String!) {
			app {
				byId(appId: $appId) {
					id
					updateBranches(offset: 0, limit: 10000) {
						id
						name
					}
				}
			}
		}
	`
	appId := GetExpoAppId()
	expoToken := GetExpoAccessToken()
	variables := map[string]interface{}{
		"appId": appId,
	}
	var resp struct {
		Data struct {
			App struct {
				ById struct {
					UpdateBranches []struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"updateBranches"`
				} `json:"byId"`
			} `json:"app"`
		} `json:"data"`
	}
	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "FetchExpoBranches"
	}
	ctx := context.Background()
	if err := makeGraphQLRequest(ctx, query, variables, types.ExpoAuth{
		Token: &expoToken,
	}, &resp, headers); err != nil {
		return nil, err
	}
	var branches []string
	for _, branch := range resp.Data.App.ById.UpdateBranches {
		branches = append(branches, branch.Name)
	}
	return branches, nil
}

func FetchExpoUserAccountInformations(expoAuth types.ExpoAuth) (*ExpoUserAccount, error) {
	cache := cache2.GetCache()
	var cacheKey string
	if expoAuth.Token != nil {
		h := sha256.Sum256([]byte(*expoAuth.Token))
		cacheKey = fmt.Sprintf("expoUserAccount:token:%x", h)
	} else if expoAuth.SessionSecret != nil {
		h := sha256.Sum256([]byte(*expoAuth.SessionSecret))
		cacheKey = fmt.Sprintf("expoUserAccount:session:%x", h)
	}
	if cacheKey != "" {
		if cachedValue := cache.Get(cacheKey); cachedValue != "" {
			var account ExpoUserAccount
			if err := json.Unmarshal([]byte(cachedValue), &account); err == nil {
				return &account, nil
			}
		}
	}

	query := `
		query GetCurrentUserAccount {
			me {
				id
				username
				email
			}
		}
	`

	var resp struct {
		Data struct {
			Me ExpoUserAccount `json:"me"`
		} `json:"data"`
	}

	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "FetchExpoUserAccountInformations"
	}

	ctx := context.Background()
	if err := makeGraphQLRequest(ctx, query, nil, expoAuth, &resp, headers); err != nil {
		return nil, err
	}

	if cacheKey != "" {
		if cacheValue, err := json.Marshal(resp.Data.Me); err == nil {
			ttl := 300
			_ = cache.Set(cacheKey, string(cacheValue), &ttl)
		}
	}

	return &resp.Data.Me, nil
}

func FetchSelfExpoUsername() string {
	configuredOwnerUsername := config.GetEnv("EXPO_OWNER_USERNAME")
	if configuredOwnerUsername != "" {
		return configuredOwnerUsername
	}
	cache := cache2.GetCache()
	token := GetExpoAccessToken()
	if token == "" {
		return ""
	}
	cacheKey := fmt.Sprintf("selfExpoUsername:%s:%x", version.Version, sha256.Sum256([]byte(token)))
	if cachedValue := cache.Get(cacheKey); cachedValue != "" {
		return cachedValue
	}
	expoAccount, err := FetchExpoUserAccountInformations(types.ExpoAuth{
		Token: &token,
	})
	if err != nil {
		return ""
	}
	ttl := 86400
	_ = cache.Set(cacheKey, expoAccount.Username, &ttl)
	return expoAccount.Username
}

func ComputeChannelMappingCacheKey(channelName string) string {
	return fmt.Sprintf("channelMapping:%s:%s", version.Version, channelName)
}

func FetchExpoChannelMapping(channelName string) (*ExpoChannelMapping, error) {
	if IsStaticChannelMappingMode() {
		mappings, err := GetStaticChannelBranchMappings()
		if err != nil {
			return nil, err
		}
		for _, mapping := range mappings {
			if mapping.ChannelName == channelName {
				return &ExpoChannelMapping{
					Id:         mapping.ChannelName,
					BranchName: mapping.BranchName,
				}, nil
			}
		}
		return nil, nil
	}
	cache := cache2.GetCache()
	cacheKey := ComputeChannelMappingCacheKey(channelName)
	if cachedValue := cache.Get(cacheKey); cachedValue != "" {
		var mapping ExpoChannelMapping
		if err := json.Unmarshal([]byte(cachedValue), &mapping); err != nil {
			log.Printf("[ChannelMapping] cache unmarshal error for key=%s: %v", cacheKey, err)
		} else {
			return &mapping, nil
		}
	}

	query := `
		query FetchAppChannel($appId: String!, $channelName: String!) {
			app {
				byId(appId: $appId) {
					id
					updateBranches(offset: 0, limit: 10000) {
						id
						name
					}
					updateChannelByName(name: $channelName) {
						id
						name
						branchMapping
					}
				}
			}
		}
	`

	appId := GetExpoAppId()
	expoToken := GetExpoAccessToken()
	variables := map[string]interface{}{
		"appId":       appId,
		"channelName": channelName,
	}

	var resp struct {
		Data struct {
			App struct {
				ById struct {
					UpdateBranches []struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"updateBranches"`
					UpdateChannelByName struct {
						ID            string `json:"id"`
						BranchMapping string `json:"branchMapping"`
					} `json:"updateChannelByName"`
				} `json:"byId"`
			} `json:"app"`
		} `json:"data"`
	}

	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "FetchExpoChannelMapping"
	}
	ctx := context.Background()
	if err := makeGraphQLRequest(ctx, query, variables, types.ExpoAuth{Token: &expoToken}, &resp, headers); err != nil {
		return nil, err
	}

	var branchMapping BranchMapping
	if err := json.Unmarshal([]byte(resp.Data.App.ById.UpdateChannelByName.BranchMapping), &branchMapping); err != nil {
		return nil, err
	}

	var branchID string
	for _, mapping := range branchMapping.Data {
		var logic string
		if json.Unmarshal(mapping.BranchMappingLogic, &logic) == nil && logic == "true" {
			branchID = mapping.BranchId
			break
		}
	}
	if branchID == "" {
		return nil, nil
	}

	var branchName string
	for _, branch := range resp.Data.App.ById.UpdateBranches {
		if branch.ID == branchID {
			branchName = branch.Name
			break
		}
	}
	if branchName == "" {
		return nil, nil
	}

	result := &ExpoChannelMapping{
		Id:         resp.Data.App.ById.UpdateChannelByName.ID,
		BranchName: branchName,
	}
	if cacheValue, err := json.Marshal(result); err == nil {
		ttl := 60
		_ = cache.Set(cacheKey, string(cacheValue), &ttl)
	}
	return result, nil
}

func FetchExpoBranchesMapping() ([]ExpoBranchMapping, error) {
	if IsStaticChannelMappingMode() {
		mappings, err := GetStaticChannelBranchMappings()
		if err != nil {
			return nil, err
		}
		branchMappings := make([]ExpoBranchMapping, 0, len(mappings))
		for _, mapping := range mappings {
			channelName := mapping.ChannelName
			branchMappings = append(branchMappings, ExpoBranchMapping{
				BranchName:  mapping.BranchName,
				BranchId:    mapping.BranchName,
				ChannelName: &channelName,
			})
		}
		return branchMappings, nil
	}
	query := `
		query FetchAppChannel($appId: String!) {
			app {
				byId(appId: $appId) {
					id
					updateBranches(offset: 0, limit: 10000) {
						id
						name
					}
					updateChannels(offset: 0, limit: 10000) {
						id
						name
						branchMapping
					}
				}
			}
		}
	`

	appId := GetExpoAppId()
	expoToken := GetExpoAccessToken()
	variables := map[string]interface{}{"appId": appId}

	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "FetchExpoBranches"
	}

	var resp struct {
		Data struct {
			App struct {
				ById struct {
					UpdateBranches []struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"updateBranches"`
					UpdateChannels []struct {
						ID            string `json:"id"`
						Name          string `json:"name"`
						BranchMapping string `json:"branchMapping"`
					} `json:"updateChannels"`
				} `json:"byId"`
			} `json:"app"`
		} `json:"data"`
	}

	ctx := context.Background()
	if err := makeGraphQLRequest(ctx, query, variables, types.ExpoAuth{
		Token: &expoToken,
	}, &resp, headers); err != nil {
		return nil, err
	}

	branchIDToChannels := make(map[string][]string)
	for _, channel := range resp.Data.App.ById.UpdateChannels {
		var mapping BranchMapping
		if err := json.Unmarshal([]byte(channel.BranchMapping), &mapping); err != nil {
			return nil, err
		}

		for _, m := range mapping.Data {
			var logic string
			if json.Unmarshal(m.BranchMappingLogic, &logic) == nil && logic == "true" {
				branchIDToChannels[m.BranchId] = append(branchIDToChannels[m.BranchId], channel.Name)
			}
		}
	}

	var branchMappings []ExpoBranchMapping
	for _, branch := range resp.Data.App.ById.UpdateBranches {
		channelNames, found := branchIDToChannels[branch.ID]
		if !found || len(channelNames) == 0 {
			branchMappings = append(branchMappings, ExpoBranchMapping{
				BranchName:  branch.Name,
				BranchId:    branch.ID,
				ChannelName: nil,
			})
			continue
		}

		for _, channelName := range channelNames {
			cn := channelName
			branchMappings = append(branchMappings, ExpoBranchMapping{
				BranchName:  branch.Name,
				BranchId:    branch.ID,
				ChannelName: &cn,
			})
		}
	}

	return branchMappings, nil
}

func CreateBranch(branch string) error {
	if IsStaticChannelMappingMode() {
		return nil
	}
	query := `
		mutation CreateUpdateBranchForAppMutation($appId: ID!, $name: String!) {
		  updateBranch {
			createUpdateBranchForApp(appId: $appId, name: $name) {
			  id
			}
		  }
		}
	`
	appId := GetExpoAppId()
	variables := map[string]interface{}{
		"appId": appId,
		"name":  branch,
	}
	token := GetExpoAccessToken()
	headers := map[string]string{}
	if config.IsTestMode() {
		headers["operationName"] = "CreateBranch"
	}
	ctx := context.Background()
	resp := struct{}{}
	return makeGraphQLRequest(ctx, query, variables, types.ExpoAuth{
		Token: &token,
	}, &resp, headers)
}

type ExpoApp struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}
