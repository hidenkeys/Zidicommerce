package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	GoogleOAuthClientID           string
	OrganizationHardDeleteEnabled bool
	ControlledBeta                bool
	AppName                       string
	AppEnv                        string
	ServerHost                    string
	ServerPort                    string
	LogLevel                      string
	MigrationsDir                 string
	CORSOrigins                   string
	Database                      DatabaseConfig
	JWT                           JWTConfig
	Payment                       PaymentConfig
	Email                         EmailConfig
	FieldService                  FieldServiceConfig
	AI                            AIConfig
	Channels                      ChannelConfig
}

// FieldServiceConfig controls the optional field-service pilot tenant. Seeding
// is opt-in and never runs unless SeedDemo is explicitly enabled.
type FieldServiceConfig struct {
	SeedDemo          bool
	DemoPassword      string
	ProviderPortalURL string
	PilotSeedProfile  string
	PilotPassword     string
	// Adopt* move an already-configured WhatsApp number to another workspace at
	// startup, for deployments whose database has no public endpoint.
	AdoptPhoneNumberID string
	AdoptTargetOrgSlug string
	AdoptVerifyToken   string
	AdoptBotID         string
}

type DatabaseConfig struct {
	URL      string
	Host     string
	Port     string
	Name     string
	User     string
	Password string
	SSLMode  string
	Timezone string
}

type JWTConfig struct {
	Secret     string
	Issuer     string
	TTLMinutes int
}

type PaymentConfig struct {
	PaystackReturnURL   string
	Provider            string
	PaystackSecret      string
	SecretEncryptionKey string
}

type AIConfig struct {
	AssistantModel             string
	AssistantImportModel       string
	AssistantFallbackModel     string
	AssistantMock              bool
	AssistantMonthlyLimitUSD   float64
	AssistantHourlyImportLimit int
	Provider                   string
	Model                      string
	OllamaBaseURL              string
	OllamaChatModel            string
	GatewayAPIKey              string
	GatewayBaseURL             string
	GatewayModel               string
	GroqAPIKey                 string
	GroqBaseURL                string
	GroqModel                  string
	MaxToolCalls               int
	EmbeddingsEnabled          bool
	VectorSearchEnabled        bool
	EmbeddingProvider          string
	EmbeddingBaseURL           string
	EmbeddingModel             string
	EmbeddingDimensions        int
	VectorSearchThreshold      float64
}

type ChannelConfig struct {
	SecretEncryptionKey          string
	WhatsAppGraphBaseURL         string
	WhatsAppWebhookPublicBaseURL string
	WhatsAppSignatureBypass      bool
	WhatsAppTesterNumbers        []string
	WhatsAppFlowsEnabled         bool
	WhatsAppFlowsTestWABAID      string
	WhatsAppFlowsTestPhoneID     string
	MetaAppID                    string
	MetaAppSecret                string
	MetaEmbeddedConfigurationID  string
	MetaSignupSandboxWABAID      string
	MetaSignupSandboxPhoneID     string
	MetaGraphAPIVersion          string
	MetaWebhookVerifyToken       string
	MetaAdvancedAccess           bool
	FacebookOAuthBaseURL         string
	InstagramOAuthBaseURL        string
	InstagramAPIOAuthBaseURL     string
	InstagramGraphBaseURL        string
	TikTokClientKey              string
	TikTokClientSecret           string
	TikTokAuthorizeURL           string
	TikTokAPIBaseURL             string
	TikTokVerifiedAccess         bool
}

type EmailConfig struct {
	Mode       string
	SMTPHost   string
	SMTPPort   string
	SMTPUser   string
	SMTPPass   string
	From       string
	FromName   string
	TLSMode    string
	AppBaseURL string
}

func Load() (Config, error) {
	cfg := Config{
		GoogleOAuthClientID:           strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID")),
		OrganizationHardDeleteEnabled: strings.EqualFold(strings.TrimSpace(os.Getenv("ORGANIZATION_HARD_DELETE_ENABLED")), "true"),
		ControlledBeta:                boolEnv("CONTROLLED_BETA", false),
		AppName:                       getenv("APP_NAME", "zidicommerce"),
		AppEnv:                        getenv("APP_ENV", "development"),
		ServerHost:                    strings.TrimSpace(os.Getenv("SERVER_HOST")),
		ServerPort:                    getenv("SERVER_PORT", "8080"),
		LogLevel:                      getenv("LOG_LEVEL", "info"),
		MigrationsDir:                 getenv("MIGRATIONS_DIR", "migrations"),
		CORSOrigins:                   getenv("CORS_ALLOWED_ORIGINS", "http://localhost:3000"),
		Database: DatabaseConfig{
			URL:      os.Getenv("DATABASE_URL"),
			Host:     getenv("DATABASE_HOST", "localhost"),
			Port:     getenv("DATABASE_PORT", "5432"),
			Name:     getenv("DATABASE_NAME", "zidicommerce"),
			User:     getenv("DATABASE_USER", "postgres"),
			Password: os.Getenv("DATABASE_PASSWORD"),
			SSLMode:  getenv("DATABASE_SSLMODE", "disable"),
			Timezone: getenv("DATABASE_TIMEZONE", "Africa/Lagos"),
		},
		JWT: JWTConfig{
			Secret: getenv("JWT_SECRET", ""),
			Issuer: getenv("JWT_ISSUER", "zidicommerce"),
		},
		Payment: PaymentConfig{
			PaystackReturnURL:   strings.TrimSpace(os.Getenv("PAYSTACK_RETURN_URL")),
			Provider:            getenv("PAYMENT_PROVIDER", "test"),
			PaystackSecret:      os.Getenv("PAYSTACK_SECRET_KEY"),
			SecretEncryptionKey: os.Getenv("PAYMENT_SECRET_ENCRYPTION_KEY"),
		},
		FieldService: FieldServiceConfig{
			SeedDemo:           strings.EqualFold(strings.TrimSpace(os.Getenv("FIELD_SERVICE_DEMO_SEED")), "true"),
			DemoPassword:       strings.TrimSpace(os.Getenv("FIELD_SERVICE_DEMO_PASSWORD")),
			ProviderPortalURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("FIELD_SERVICE_PORTAL_URL")), "/"),
			PilotSeedProfile:   strings.TrimSpace(os.Getenv("FIELD_SERVICE_PILOT_SEED_PROFILE")),
			PilotPassword:      strings.TrimSpace(os.Getenv("FIELD_SERVICE_PILOT_PASSWORD")),
			AdoptPhoneNumberID: strings.TrimSpace(os.Getenv("WHATSAPP_ADOPT_PHONE_NUMBER_ID")),
			AdoptTargetOrgSlug: strings.TrimSpace(os.Getenv("WHATSAPP_ADOPT_TARGET_ORG_SLUG")),
			AdoptVerifyToken:   strings.TrimSpace(os.Getenv("WHATSAPP_ADOPT_VERIFY_TOKEN")),
			AdoptBotID:         strings.TrimSpace(os.Getenv("WHATSAPP_ADOPT_BOT_ID")),
		},
		AI: AIConfig{
			Provider:              getenv("AI_PROVIDER", "ollama"),
			Model:                 strings.TrimSpace(os.Getenv("AI_MODEL")),
			OllamaBaseURL:         strings.TrimRight(getenv("OLLAMA_BASE_URL", "http://127.0.0.1:11434"), "/"),
			OllamaChatModel:       getenv("OLLAMA_CHAT_MODEL", "llama3.2:3b"),
			GatewayAPIKey:         strings.TrimSpace(os.Getenv("AI_GATEWAY_API_KEY")),
			GatewayBaseURL:        getenv("AI_GATEWAY_BASE_URL", "https://ai-gateway.vercel.sh/v1"),
			GatewayModel:          getenv("AI_GATEWAY_MODEL", "anthropic/claude-sonnet-4.6"),
			GroqAPIKey:            strings.TrimSpace(os.Getenv("GROQ_API_KEY")),
			GroqBaseURL:           strings.TrimRight(getenv("GROQ_BASE_URL", "https://api.groq.com/openai/v1"), "/"),
			GroqModel:             getenv("GROQ_MODEL", "openai/gpt-oss-20b"),
			EmbeddingsEnabled:     boolEnv("AI_EMBEDDINGS_ENABLED", false),
			VectorSearchEnabled:   boolEnv("AI_VECTOR_SEARCH_ENABLED", false),
			EmbeddingProvider:     getenv("AI_EMBEDDING_PROVIDER", "disabled"),
			EmbeddingBaseURL:      strings.TrimRight(getenv("AI_EMBEDDING_BASE_URL", getenv("OLLAMA_BASE_URL", "http://127.0.0.1:11434")), "/"),
			EmbeddingModel:        getenv("AI_EMBEDDING_MODEL", "text-embedding-3-small"),
			EmbeddingDimensions:   intEnv("AI_EMBEDDING_DIMENSIONS", 1536),
			VectorSearchThreshold: floatEnv("AI_VECTOR_SEARCH_THRESHOLD", 0.72),
		},
		Channels: ChannelConfig{
			SecretEncryptionKey:          strings.TrimSpace(os.Getenv("CHANNEL_SECRET_ENCRYPTION_KEY")),
			WhatsAppGraphBaseURL:         strings.TrimRight(getenv("WHATSAPP_GRAPH_BASE_URL", "https://graph.facebook.com"), "/"),
			WhatsAppWebhookPublicBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("WHATSAPP_WEBHOOK_PUBLIC_BASE_URL")), "/"),
			WhatsAppSignatureBypass:      boolEnv("WHATSAPP_SIGNATURE_BYPASS", false),
			WhatsAppFlowsEnabled:         boolEnv("WHATSAPP_FLOWS_ENABLED", false),
			WhatsAppFlowsTestWABAID:      strings.TrimSpace(os.Getenv("WHATSAPP_FLOWS_TEST_WABA_ID")),
			WhatsAppFlowsTestPhoneID:     strings.TrimSpace(os.Getenv("WHATSAPP_FLOWS_TEST_PHONE_ID")),
			MetaAppID:                    strings.TrimSpace(os.Getenv("META_APP_ID")),
			MetaAppSecret:                strings.TrimSpace(os.Getenv("META_APP_SECRET")),
			MetaEmbeddedConfigurationID:  strings.TrimSpace(os.Getenv("META_EMBEDDED_SIGNUP_CONFIGURATION_ID")),
			MetaSignupSandboxWABAID:      strings.TrimSpace(os.Getenv("META_SIGNUP_SANDBOX_WABA_ID")),
			MetaSignupSandboxPhoneID:     strings.TrimSpace(os.Getenv("META_SIGNUP_SANDBOX_PHONE_ID")),
			MetaGraphAPIVersion:          strings.TrimSpace(os.Getenv("META_GRAPH_API_VERSION")),
			MetaWebhookVerifyToken:       strings.TrimSpace(os.Getenv("META_WEBHOOK_VERIFY_TOKEN")),
			MetaAdvancedAccess:           boolEnv("META_ADVANCED_ACCESS", false),
			FacebookOAuthBaseURL:         strings.TrimRight(getenv("FACEBOOK_OAUTH_BASE_URL", "https://www.facebook.com"), "/"),
			InstagramOAuthBaseURL:        strings.TrimRight(getenv("INSTAGRAM_OAUTH_BASE_URL", "https://www.instagram.com"), "/"),
			InstagramAPIOAuthBaseURL:     strings.TrimRight(getenv("INSTAGRAM_API_OAUTH_BASE_URL", "https://api.instagram.com"), "/"),
			InstagramGraphBaseURL:        strings.TrimRight(getenv("INSTAGRAM_GRAPH_BASE_URL", "https://graph.instagram.com"), "/"),
			TikTokClientKey:              strings.TrimSpace(os.Getenv("TIKTOK_CLIENT_KEY")),
			TikTokClientSecret:           strings.TrimSpace(os.Getenv("TIKTOK_CLIENT_SECRET")),
			TikTokAuthorizeURL:           strings.TrimRight(getenv("TIKTOK_AUTHORIZE_URL", "https://www.tiktok.com/v2/auth/authorize/"), "/") + "/",
			TikTokAPIBaseURL:             strings.TrimRight(getenv("TIKTOK_API_BASE_URL", "https://open.tiktokapis.com"), "/"),
			TikTokVerifiedAccess:         boolEnv("TIKTOK_VERIFIED_ACCESS", false),
		},
		Email: EmailConfig{
			Mode:       getenv("EMAIL_MODE", "log"),
			SMTPHost:   os.Getenv("SMTP_HOST"),
			SMTPPort:   getenv("SMTP_PORT", "587"),
			SMTPUser:   firstEnv("SMTP_USER", "SMTP_USERNAME"),
			SMTPPass:   os.Getenv("SMTP_PASSWORD"),
			From:       getenv("EMAIL_FROM", getenv("SMTP_FROM_EMAIL", "noreply@zidicommerce.local")),
			FromName:   getenv("EMAIL_FROM_NAME", getenv("SMTP_FROM_NAME", "ZidiCommerce")),
			TLSMode:    getenv("SMTP_TLS", "starttls"),
			AppBaseURL: getenv("APP_BASE_URL", "http://localhost:3000"),
		},
	}

	if cfg.OrganizationHardDeleteEnabled && strings.EqualFold(cfg.AppEnv, "production") {
		return Config{}, errors.New("ORGANIZATION_HARD_DELETE_ENABLED cannot be enabled in production")
	}

	ttl, err := strconv.Atoi(getenv("JWT_TTL_MINUTES", "1440"))
	if err != nil || ttl <= 0 {
		return Config{}, errors.New("JWT_TTL_MINUTES must be a positive integer")
	}
	cfg.JWT.TTLMinutes = ttl
	maxToolCalls, err := strconv.Atoi(getenv("AI_MAX_TOOL_CALLS", "4"))
	if err != nil || maxToolCalls <= 0 {
		return Config{}, errors.New("AI_MAX_TOOL_CALLS must be a positive integer")
	}
	cfg.AI.MaxToolCalls = maxToolCalls
	cfg.AI.AssistantModel = getenv("AI_ASSISTANT_MODEL", cfg.AI.GatewayModel)
	cfg.AI.AssistantImportModel = getenv("AI_ASSISTANT_IMPORT_MODEL", cfg.AI.AssistantModel)
	cfg.AI.AssistantFallbackModel = strings.TrimSpace(os.Getenv("AI_ASSISTANT_FALLBACK_MODEL"))
	cfg.AI.AssistantMock, err = strconv.ParseBool(getenv("AI_ASSISTANT_MOCK", "false"))
	if err != nil {
		return Config{}, errors.New("AI_ASSISTANT_MOCK must be a boolean")
	}
	cfg.AI.AssistantMonthlyLimitUSD, err = strconv.ParseFloat(getenv("AI_ASSISTANT_MONTHLY_LIMIT_USD", "20"), 64)
	if err != nil || !(cfg.AI.AssistantMonthlyLimitUSD >= 0) || cfg.AI.AssistantMonthlyLimitUSD > 1000000 {
		return Config{}, errors.New("AI_ASSISTANT_MONTHLY_LIMIT_USD must be between 0 and 1000000")
	}
	cfg.AI.AssistantHourlyImportLimit, err = strconv.Atoi(getenv("AI_ASSISTANT_HOURLY_IMPORT_LIMIT", "10"))
	if err != nil || cfg.AI.AssistantHourlyImportLimit < 1 {
		return Config{}, errors.New("AI_ASSISTANT_HOURLY_IMPORT_LIMIT must be positive")
	}

	if cfg.AI.EmbeddingDimensions <= 0 {
		return Config{}, errors.New("AI_EMBEDDING_DIMENSIONS must be a positive integer")
	}
	if cfg.AI.VectorSearchThreshold <= 0 || cfg.AI.VectorSearchThreshold > 1 {
		return Config{}, errors.New("AI_VECTOR_SEARCH_THRESHOLD must be between 0 and 1")
	}
	if strings.EqualFold(cfg.AppEnv, "production") && cfg.Channels.WhatsAppSignatureBypass {
		return Config{}, errors.New("WHATSAPP_SIGNATURE_BYPASS cannot be enabled in production")
	}
	if returnURL := cfg.Payment.PaystackReturnURL; returnURL != "" {
		parsed, err := url.Parse(returnURL)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
			return Config{}, errors.New("PAYSTACK_RETURN_URL must be an absolute HTTPS page URL without credentials, query or fragment")
		}
	}
	if baseURL := cfg.Channels.WhatsAppWebhookPublicBaseURL; baseURL != "" {
		parsed, parseErr := url.Parse(baseURL)
		if parseErr != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return Config{}, errors.New("WHATSAPP_WEBHOOK_PUBLIC_BASE_URL must be an absolute HTTP or HTTPS origin without a path")
		}
		if strings.EqualFold(cfg.AppEnv, "production") && parsed.Scheme != "https" {
			return Config{}, errors.New("WHATSAPP_WEBHOOK_PUBLIC_BASE_URL must use HTTPS in production")
		}
	}

	if raw, configured := os.LookupEnv("WHATSAPP_TESTER_NUMBERS"); configured {
		for _, value := range strings.Split(raw, ",") {
			number := strings.TrimPrefix(strings.TrimSpace(value), "+")
			if len(number) < 8 || len(number) > 15 || number[0] == '0' ||
				strings.IndexFunc(number, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
				return Config{}, errors.New("WHATSAPP_TESTER_NUMBERS must contain international phone numbers")
			}
			cfg.Channels.WhatsAppTesterNumbers = append(cfg.Channels.WhatsAppTesterNumbers, number)
		}
	}

	if cfg.ControlledBeta && cfg.Channels.WhatsAppFlowsEnabled {
		if cfg.AppEnv != "staging" || cfg.Channels.WhatsAppFlowsTestWABAID == "" || cfg.Channels.WhatsAppFlowsTestPhoneID == "" || len(cfg.Channels.WhatsAppTesterNumbers) == 0 {
			return Config{}, errors.New("Controlled beta Flows require staging, a designated WABA and phone, and tester numbers")
		}
	}
	if cfg.ControlledBeta {
		if cfg.Payment.Provider != "paystack" || (cfg.Payment.PaystackSecret != "" && !strings.HasPrefix(strings.TrimSpace(cfg.Payment.PaystackSecret), "sk_test_")) {
			return Config{}, errors.New("CONTROLLED_BETA requires Paystack test mode")
		}
		if cfg.Channels.WhatsAppSignatureBypass || cfg.FieldService.SeedDemo || cfg.FieldService.PilotSeedProfile != "" || cfg.FieldService.AdoptPhoneNumberID != "" {
			return Config{}, errors.New("CONTROLLED_BETA requires signed WhatsApp with seeds and number adoption disabled")
		}
	}

	if cfg.JWT.Secret == "" {
		return Config{}, errors.New("JWT_SECRET is required")
	}
	if cfg.ServerPort == "" {
		return Config{}, errors.New("SERVER_PORT is required")
	}
	if err := cfg.Email.validate(cfg.AppEnv); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func (c EmailConfig) validate(appEnv string) error {
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	if strings.EqualFold(appEnv, "production") && mode != "smtp" {
		return errors.New("EMAIL_MODE must be smtp in production")
	}
	if mode != "smtp" {
		return nil
	}
	if strings.TrimSpace(c.SMTPHost) == "" || strings.TrimSpace(c.SMTPUser) == "" || strings.TrimSpace(c.SMTPPass) == "" || strings.TrimSpace(c.From) == "" {
		return errors.New("SMTP_HOST, SMTP_USER, SMTP_PASSWORD, and EMAIL_FROM are required when EMAIL_MODE=smtp")
	}
	if strings.Contains(strings.ToLower(c.AppBaseURL), "localhost") && strings.EqualFold(appEnv, "production") {
		return errors.New("APP_BASE_URL must be the production admin URL")
	}
	return nil
}

func (c DatabaseConfig) DSN() string {
	if strings.TrimSpace(c.URL) != "" {
		return c.URL
	}
	return fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s port=%s sslmode=%s TimeZone=%s",
		quoteDSNValue(c.Host),
		quoteDSNValue(c.User),
		quoteDSNValue(c.Password),
		quoteDSNValue(c.Name),
		quoteDSNValue(c.Port),
		quoteDSNValue(c.SSLMode),
		quoteDSNValue(c.Timezone),
	)
}

// libpq keyword values must escape quotes and backslashes, including empty values.
func quoteDSNValue(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(value) + "'"
}

func (c JWTConfig) TTL() time.Duration {
	return time.Duration(c.TTLMinutes) * time.Minute
}

func NewLogger(level string) *slog.Logger {
	var parsed slog.Level
	switch strings.ToLower(level) {
	case "debug":
		parsed = slog.LevelDebug
	case "warn":
		parsed = slog.LevelWarn
	case "error":
		parsed = slog.LevelError
	default:
		parsed = slog.LevelInfo
	}

	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parsed}))
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func firstEnv(keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

func boolEnv(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return strings.EqualFold(value, "true") || value == "1" || strings.EqualFold(value, "yes")
}

func intEnv(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func floatEnv(key string, fallback float64) float64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return parsed
}
