package config

import (
	"encoding/json"
	"expo-open-ota/internal/helpers"
	"flag"
	"log"
	"os"

	"github.com/joho/godotenv"
)

func validateStorageMode(storageMode string) bool {
	return storageMode == "local" || storageMode == "s3" || storageMode == "gcs"
}

func validateChannelMappingMode(channelMappingMode string) bool {
	return channelMappingMode == "expo" || channelMappingMode == "static"
}

type staticChannelBranchMapping struct {
	ChannelName string `json:"channelName"`
	BranchName  string `json:"branchName"`
}

func validateStaticChannelBranchMappings(raw string) bool {
	var mappings []staticChannelBranchMapping
	if err := json.Unmarshal([]byte(raw), &mappings); err != nil {
		log.Printf("CHANNEL_BRANCH_MAPPINGS_JSON invalid JSON: %v", err)
		return false
	}
	if len(mappings) == 0 {
		log.Printf("CHANNEL_BRANCH_MAPPINGS_JSON must contain at least one mapping")
		return false
	}
	for _, mapping := range mappings {
		if mapping.ChannelName == "" || mapping.BranchName == "" {
			log.Printf("CHANNEL_BRANCH_MAPPINGS_JSON contains an empty channelName or branchName")
			return false
		}
	}
	return true
}

func GetPort() string {
	port := GetEnv("PORT")
	if port == "" {
		port = "3000"
	}
	return port
}

func validateBucketParams(storageMode string) bool {
	switch storageMode {
	case "s3":
		bucketName := GetEnv("S3_BUCKET_NAME")
		if bucketName == "" {
			log.Printf("S3_BUCKET_NAME not set")
			return false
		}
		region := GetEnv("AWS_REGION")
		if region == "" {
			log.Printf("AWS_REGION not set")
			return false
		}
	case "gcs":
		bucketName := GetEnv("GCS_BUCKET_NAME")
		if bucketName == "" {
			log.Printf("GCS_BUCKET_NAME not set")
			return false
		}
	case "local":
		// Already handled by default values
		return true
	default:
		return false
	}
	return true
}

func validateBaseUrl(baseUrl string) bool {
	return baseUrl != "" && helpers.IsValidURL(baseUrl)
}

func IsTestMode() bool {
	return flag.Lookup("test.v") != nil
}

func resolveDefaultBaseUrl() string {
	port := os.Getenv("PORT")
	if port == "" {
		return "http://localhost:3000"
	}
	return "http://localhost:" + port
}

func LoadConfig() {
	err := godotenv.Load()
	if err != nil {
		log.Printf("No .env file found, continuing with runtime environment variables.")
	}
	storageMode := GetEnv("STORAGE_MODE")
	if !validateStorageMode(storageMode) {
		log.Fatalf("Invalid STORAGE_MODE: %s", storageMode)
	}
	bucketParamsValid := validateBucketParams(storageMode)
	if !bucketParamsValid {
		log.Fatalf("Invalid bucket parameters")
	}
	baseUrl := GetEnv("BASE_URL")
	if !validateBaseUrl(baseUrl) {
		log.Fatalf("Invalid BASE_URL: %s", baseUrl)
	}
	channelMappingMode := GetEnv("CHANNEL_MAPPING_MODE")
	if !validateChannelMappingMode(channelMappingMode) {
		log.Fatalf("Invalid CHANNEL_MAPPING_MODE: %s", channelMappingMode)
	}
	if channelMappingMode == "static" {
		if !validateStaticChannelBranchMappings(GetEnv("CHANNEL_BRANCH_MAPPINGS_JSON")) {
			log.Fatalf("Invalid CHANNEL_BRANCH_MAPPINGS_JSON")
		}
	}
	expoToken := GetEnv("EXPO_ACCESS_TOKEN")
	expoAppId := GetEnv("EXPO_APP_ID")
	expoOwnerUsername := GetEnv("EXPO_OWNER_USERNAME")
	if expoToken == "" && expoOwnerUsername == "" {
		log.Fatalf("Either EXPO_ACCESS_TOKEN or EXPO_OWNER_USERNAME must be set")
	}
	if channelMappingMode == "expo" && expoAppId == "" {
		log.Fatalf("EXPO_APP_ID not set")
	}
	jwtSecret := GetEnv("JWT_SECRET")
	if jwtSecret == "" {
		log.Fatalf("JWT_SECRET not set")
	}
}

var DefaultEnvValues = map[string]string{
	"LOCAL_BUCKET_BASE_PATH":       "./updates",
	"STORAGE_MODE":                 "local",
	"BASE_URL":                     resolveDefaultBaseUrl(),
	"CHANNEL_MAPPING_MODE":         "expo",
	"CHANNEL_BRANCH_MAPPINGS_JSON": "",
	"PUBLIC_LOCAL_EXPO_KEY_PATH":   "./keyStore/public-key.pem",
	"PRIVATE_LOCAL_EXPO_KEY_PATH":  "./keyStore/private-key.pem",
	"KEYS_STORAGE_TYPE":            "local",
	"EXPO_OWNER_USERNAME":          "",
	"JWT_SECRET":                   "",
	"AWS_REGION":                   "eu-west-3",
	"AWS_BASE_ENDPOINT":            "",
}

func GetEnv(key string) string {
	value := os.Getenv(key)
	if value == "" {
		defaultValue := DefaultEnvValues[key]
		if defaultValue != "" {
			return defaultValue
		}
		return ""
	}
	return value
}
