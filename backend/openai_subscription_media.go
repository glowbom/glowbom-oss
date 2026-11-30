package main

import (
	"errors"
	"os"
	"strings"
)

const chatGPTSubscriptionMediaFlag = "GLOWBOM_ENABLE_CHATGPT_SUBSCRIPTION_MEDIA"

var errChatGPTSubscriptionMediaDisabled = errors.New("ChatGPT subscription images are disabled. Choose an image API key or your Glowbom account.")

func chatGPTSubscriptionMediaEnabled() bool {
	return experimentalFeaturesEnabled(strings.TrimSpace(os.Getenv(chatGPTSubscriptionMediaFlag)) == "1")
}

func requireChatGPTSubscriptionMedia() error {
	if !chatGPTSubscriptionMediaEnabled() {
		return errChatGPTSubscriptionMediaDisabled
	}
	return nil
}
