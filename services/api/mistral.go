package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client léger pour appeler Mistral via un Agent.

const mistralBaseURL = "https://api.mistral.ai/v1"

type MistralClient struct {
	apiKey  string
	agentID string
	model   string
	maxFast int
	maxDeep int
	temp    float64
	client  *http.Client
	ttl     time.Duration

	mu    sync.Mutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	value     string
	expiresAt time.Time
}

func NewMistralClient(cfg Config) *MistralClient {
	return &MistralClient{
		apiKey:  cfg.MistralAPIKey,
		agentID: cfg.MistralAgentID,
		model:   cfg.MistralModel,
		maxFast: cfg.MistralMaxTokensFast,
		maxDeep: cfg.MistralMaxTokensDeep,
		temp:    cfg.MistralTemperature,
		client: &http.Client{
			// Certaines réponses peuvent être un peu longues sur des questions techniques,
			// on laisse donc une marge confortable avant de considérer que c'est un timeout.
			Timeout: time.Duration(cfg.MistralTimeoutMS) * time.Millisecond,
		},
		ttl:   time.Duration(cfg.MistralCacheTTLSeconds) * time.Second,
		cache: map[string]cacheEntry{},
	}
}

// Pour coller au curl officiel Mistral que tu utilises :
//
//	POST https://api.mistral.ai/v1/conversations
//	Headers: X-API-KEY: <clé>
//	Body: { "agent_id": "...", "inputs": "Hello there!" }
type mistralInvocationRequest struct {
	AgentID string `json:"agent_id"`
	Inputs  string `json:"inputs"`
}

// La réponse complète des conversations est riche, mais pour le chatbot
// on peut simplement renvoyer le corps brut, lisible dans le frontend.

func (m *MistralClient) enabled() bool {
	return m != nil && m.apiKey != "" && m.agentID != ""
}

func (m *MistralClient) cached(key string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ttl <= 0 {
		return "", false
	}
	if e, ok := m.cache[key]; ok {
		if time.Now().Before(e.expiresAt) {
			return e.value, true
		}
		delete(m.cache, key)
	}
	return "", false
}

func (m *MistralClient) setCache(key, value string) {
	if m.ttl <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// petite limite naïve pour éviter de grossir à l’infini
	if len(m.cache) > 256 {
		// purge opportuniste
		now := time.Now()
		for k, v := range m.cache {
			if now.After(v.expiresAt) {
				delete(m.cache, k)
			}
		}
		// si toujours trop grand, reset (simple mais safe)
		if len(m.cache) > 256 {
			m.cache = map[string]cacheEntry{}
		}
	}
	m.cache[key] = cacheEntry{value: value, expiresAt: time.Now().Add(m.ttl)}
}

// invokeAgent appelle soit un agent (/conversations) soit un modèle (/chat/completions) si cfg.MistralModel est défini.
// On renvoie une string lisible (pas le JSON brut) pour réduire payload et latence côté front.
func (m *MistralClient) invokeAgent(prompt string) (string, error) {
	if !m.enabled() {
		return "", errors.New("mistral non configuré")
	}

	key := "agent:" + m.agentID + ":" + prompt
	if m.model != "" {
		key = "model:" + m.model + ":" + prompt
	}
	if v, ok := m.cached(key); ok {
		return v, nil
	}

	// Si un modèle est configuré, on privilégie chat/completions (souvent plus rapide et plus contrôlable)
	if m.model != "" {
		// le handler peut préfixer "FAST:" pour forcer un max_tokens bas
		mode := "deep"
		if strings.HasPrefix(prompt, "FAST:\n") {
			mode = "fast"
			prompt = strings.TrimPrefix(prompt, "FAST:\n")
		} else if strings.HasPrefix(prompt, "DEEP:\n") {
			mode = "deep"
			prompt = strings.TrimPrefix(prompt, "DEEP:\n")
		}
		out, err := m.invokeChatCompletions(prompt, mode)
		if err == nil && out != "" {
			m.setCache(key, out)
		}
		return out, err
	}

	body, err := json.Marshal(mistralInvocationRequest{
		AgentID: m.agentID,
		Inputs:  prompt,
	})
	if err != nil {
		return "", err
	}

	// On aligne le client Go sur le curl Mistral fourni par l'utilisateur.
	url := mistralBaseURL + "/conversations"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}

	req.Header.Set("Content-Type", "application/json")
	// Le curl officiel utilise X-API-KEY ; on fait la même chose.
	req.Header.Set("X-API-KEY", m.apiKey)

	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return "", errors.New("appel Mistral échoué avec le statut " + resp.Status)
	}

	// Pour simplifier et rester robuste face aux changements de schéma,
	// on renvoie le corps brut sous forme de string ; le frontend l'affiche tel quel.
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errors.New("réponse Mistral vide")
	}

	// Meilleure UX: si la réponse est le JSON conversation, on extrait outputs[0].content.
	raw := string(b)
	out := extractConversationContent(raw)
	if out == "" {
		out = raw
	}
	// Cache la version normalisée
	m.setCache(key, out)
	return out, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature float64       `json:"temperature,omitempty"`
	Stream      bool          `json:"stream,omitempty"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func (m *MistralClient) invokeChatCompletions(prompt string, mode string) (string, error) {
	maxTok := m.maxDeep
	if mode == "fast" {
		maxTok = m.maxFast
	}
	reqBody, err := json.Marshal(chatCompletionRequest{
		Model:       m.model,
		Messages:    []chatMessage{{Role: "user", Content: prompt}},
		MaxTokens:   maxTok,
		Temperature: m.temp,
	})
	if err != nil {
		return "", err
	}

	url := mistralBaseURL + "/chat/completions"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	// Compat: certains endpoints attendent Authorization, d’autres acceptent X-API-KEY.
	req.Header.Set("X-API-KEY", m.apiKey)
	req.Header.Set("Authorization", "Bearer "+m.apiKey)

	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", errors.New("appel Mistral échoué avec le statut " + resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errors.New("réponse Mistral vide")
	}
	var parsed chatCompletionResponse
	if err := json.Unmarshal(b, &parsed); err != nil {
		// fallback brut
		return string(b), nil
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("réponse Mistral vide (choices)")
	}
	out := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if out == "" {
		// fallback brut
		return string(b), nil
	}
	return out, nil
}

type conversationPayload struct {
	Outputs []struct {
		Content string `json:"content"`
	} `json:"outputs"`
}

func extractConversationContent(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "{") {
		return ""
	}
	var p conversationPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return ""
	}
	if len(p.Outputs) == 0 {
		return ""
	}
	return strings.TrimSpace(p.Outputs[0].Content)
}
