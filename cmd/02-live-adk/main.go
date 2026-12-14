// Command live-adk demonstrates a Gemini Live voice-agent session using the
// Google ADK (google.golang.org/adk/v2) with the liveagent library's model.
//
// Run it with:
//
//	GEMINI_API_KEY=... go run ./cmd/02-live-adk
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

type weatherArgs struct {
	City string `json:"city" jsonschema:"City name to check weather for"`
}

type weatherResult struct {
	Forecast string `json:"forecast"`
}

func getWeather(_ agent.Context, args weatherArgs) (weatherResult, error) {
	return weatherResult{
		Forecast: fmt.Sprintf("22°C and clear skies in %s", args.City),
	}, nil
}

func main() {
	ctx := context.Background()

	// 1. Initialize gemini-4-live on v1beta
	model, err := gemini.NewModel(ctx, "gemini-4-live", &genai.ClientConfig{
		APIKey:  os.Getenv("GEMINI_API_KEY"),
		Backend: genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{
			APIVersion: "v1beta",
		},
	})
	if err != nil {
		log.Fatalf("create model: %v", err)
	}

	// 2. Define a tool using functiontool
	weatherTool, err := functiontool.New(functiontool.Config{
		Name:        "get_weather",
		Description: "Returns the current weather for a city.",
	}, getWeather)
	if err != nil {
		log.Fatalf("create tool: %v", err)
	}

	// 3. Create the LLM agent
	voiceAgent, err := llmagent.New(llmagent.Config{
		Name:        "live_weather_agent",
		Model:       model,
		Instruction: "You are a concise voice assistant. Use get_weather when asked about weather.",
		Tools:       []tool.Tool{weatherTool},
	})
	if err != nil {
		log.Fatalf("create agent: %v", err)
	}

	// 4. Create an in-memory session and Runner
	sessionSvc := session.InMemoryService()
	appName := "gemini4_live_demo"
	userID := "user_1"
	sessionID := "session_1"

	if _, err := sessionSvc.Create(ctx, &session.CreateRequest{
		AppName:   appName,
		UserID:    userID,
		SessionID: sessionID,
	}); err != nil {
		log.Fatalf("create session: %v", err)
	}

	r, err := runner.New(runner.Config{
		AppName:        appName,
		Agent:          voiceAgent,
		SessionService: sessionSvc,
	})
	if err != nil {
		log.Fatalf("create runner: %v", err)
	}

	// 5. Open the bidirectional live session (must use RunLive, not Run)
	liveSession, events, err := r.RunLive(ctx, userID, sessionID, agent.LiveRunConfig{
		ResponseModalities:        []genai.Modality{genai.ModalityAudio},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
	})
	if err != nil {
		log.Fatalf("RunLive: %v", err)
	}
	defer liveSession.Close()

	// 6. Send a user turn upstream (for audio, stream RealtimeInput PCM 16kHz blobs instead)
	if err := liveSession.Send(agent.LiveRequest{
		Content: genai.NewContentFromText("What's the weather in Singapore right now?", genai.RoleUser),
	}); err != nil {
		log.Fatalf("send: %v", err)
	}

	// 7. Read downstream events (audio chunks, transcripts, tool executions)
	toolCalled := false
	receivedResponse := false
	for event, err := range events {
		if err != nil {
			log.Fatalf("stream error: %v", err)
		}
		if event.Content != nil {
			for _, part := range event.Content.Parts {
				if part.Text != "" {
					fmt.Print(part.Text)
				}
				if part.FunctionCall != nil {
					fmt.Printf("[function call: %s]\n", part.FunctionCall.Name)
					toolCalled = true
				}
			}
		}
		if event.OutputTranscription != nil && event.OutputTranscription.Text != "" {
			fmt.Print(event.OutputTranscription.Text)
			if toolCalled {
				receivedResponse = true
			}
		}
		if event.InputTranscription != nil && event.InputTranscription.Text != "" {
			fmt.Printf("[user transcription: %s]\n", event.InputTranscription.Text)
		}
		if event.TurnComplete {
			fmt.Println("\n--- Turn complete ---")
			if !toolCalled || receivedResponse {
				break
			}
		}
	}
}
