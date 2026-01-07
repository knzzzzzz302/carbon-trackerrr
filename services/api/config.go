package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

// Config contient la configuration principale de l'API.
type Config struct {
	Env            string
	Port           string
	JWTSecret      string
	DBHost         string
	DBPort         string
	DBUser         string
	DBPassword     string
	DBName         string
	MistralAPIKey  string
	MistralAgentID string
	// IA performance knobs
	MistralModel           string
	MistralTimeoutMS       int
	MistralMaxTokensFast   int
	MistralMaxTokensDeep   int
	MistralTemperature     float64
	MistralCacheTTLSeconds int
}

// LoadConfig charge la configuration à partir des variables d'environnement.
func LoadConfig() Config {
	cfg := Config{
		Env:            getEnv("API_ENV", "development"),
		Port:           getEnv("API_PORT", "8080"),
		JWTSecret:      getEnv("API_JWT_SECRET", "changeme-super-secret"),
		DBHost:         getEnv("API_DB_HOST", "localhost"),
		DBPort:         getEnv("API_DB_PORT", "5432"),
		DBUser:         getEnv("API_DB_USER", "carbonv2"),
		DBPassword:     getEnv("API_DB_PASSWORD", "carbonv2_password"),
		DBName:         getEnv("API_DB_NAME", "carbonv2"),
		MistralAPIKey:  getEnv("MISTRAL_API_KEY", "PXML059c2QesiVDtc8VcBh4NjX6OZsJq"),
		MistralAgentID: getEnv("MISTRAL_AGENT_ID", "ag_019aa6e42967756f96ee8200155ff336"),
		// Optionnel: si défini, on utilisera /chat/completions (souvent plus rapide que l'agent)
		MistralModel: getEnv("MISTRAL_MODEL", ""),
		// Réduction latence: timeout plus court par défaut (fast UX)
		MistralTimeoutMS:       getEnvInt("MISTRAL_TIMEOUT_MS", 18000),
		MistralMaxTokensFast:   getEnvInt("MISTRAL_MAX_TOKENS_FAST", 220),
		MistralMaxTokensDeep:   getEnvInt("MISTRAL_MAX_TOKENS_DEEP", 700),
		MistralTemperature:     getEnvFloat("MISTRAL_TEMPERATURE", 0.2),
		MistralCacheTTLSeconds: getEnvInt("MISTRAL_CACHE_TTL_SECONDS", 600),
	}

	if cfg.JWTSecret == "" || cfg.JWTSecret == "changeme-super-secret" {
		log.Println("[AVERTISSEMENT] API_JWT_SECRET n'est pas configuré ou utilise la valeur par défaut. Ne pas utiliser en production.")
	}

	if cfg.MistralAPIKey == "" {
		log.Println("[INFO] MISTRAL_API_KEY n'est pas configuré. Les fonctionnalités IA seront désactivées.")
	}

	return cfg
}

func (c Config) HTTPAddr() string {
	return ":" + c.Port
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		// best-effort parse
		var n int
		_, err := fmt.Sscanf(v, "%d", &n)
		if err == nil {
			return n
		}
	}
	return def
}

func getEnvFloat(key string, def float64) float64 {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		var n float64
		_, err := fmt.Sscanf(v, "%f", &n)
		if err == nil {
			return n
		}
	}
	return def
}

// NewHTTPServer crée un serveur HTTP configuré.
func NewHTTPServer(cfg Config, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:    cfg.HTTPAddr(),
		Handler: handler,
		// On laisse des marges plus larges pour les appels IA (Mistral)
		// qui peuvent prendre plusieurs dizaines de secondes sur des
		// questions complexes.
		ReadTimeout:    75 * time.Second,
		WriteTimeout:   75 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
}

// HealthHandler renvoie un handler Gin simple pour le healthcheck.
func HealthHandler(cfg Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":  "ok",
			"service": "carbonv2-api",
			"env":     cfg.Env,
		})
	}
}

// loadEnvIfExists charge un fichier .env local s'il existe.
func loadEnvIfExists() error {
	if _, err := os.Stat(".env"); err == nil {
		return godotenv.Load()
	}
	return nil
}
