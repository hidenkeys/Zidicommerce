package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai"
	aiprovider "github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/assistant"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform"
	metaadapter "github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform/meta"
	tiktokadapter "github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform/tiktok"
	whatsappadapter "github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform/whatsapp"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/config"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/database"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/email"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/fieldservice"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httpapi"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/jobs"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/migrations"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	runtimeengine "github.com/hidenkeys/zidicommerce/apps/api/internal/runtime"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	log := config.NewLogger(cfg.LogLevel)
	ctx := context.Background()

	db, sqlDB, err := database.Connect(ctx, cfg.Database)
	if err != nil {
		log.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer sqlDB.Close()

	if err := migrations.Run(ctx, sqlDB, cfg.MigrationsDir); err != nil {
		log.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}

	tokenManager := auth.NewTokenManager(cfg.JWT)
	userRepo := organization.NewUserRepository(db)
	orgRepo := organization.NewRepository(db)
	var provider core.PaymentProvider = core.SafeTestProvider{}
	if cfg.Payment.Provider == "paystack" {
		provider = core.NewPaystackProvider(cfg.Payment.PaystackSecret)
	}
	commerceService := core.NewService(db, provider)
	commerceService.ConfigureOrganizationHardDelete(cfg.OrganizationHardDeleteEnabled, cfg.AppEnv)
	commerceService.ConfigurePaystackReturnURL(cfg.Payment.PaystackReturnURL)
	channelService := channelplatform.NewService(db)
	if cfg.ControlledBeta {
		commerceService.EnableControlledBeta()
		channelService.RestrictToWhatsApp()
	}
	channelSecretKey, err := channelplatform.DecodeChannelSecretKey(cfg.Channels.SecretEncryptionKey)
	if err != nil {
		log.Error("invalid channel secret encryption key", "error", err)
		os.Exit(1)
	}
	var channelSecretStore *channelplatform.EncryptedSecretStore
	if len(channelSecretKey) > 0 {
		channelSecretStore, err = channelplatform.NewEncryptedSecretStore(db, channelSecretKey, "v1")
		if err != nil {
			log.Error("failed to configure channel secret store", "error", err)
			os.Exit(1)
		}
	}
	channelSecretResolver := channelplatform.NewDatabaseSecretResolver(db, channelSecretStore)
	metaService := metaadapter.NewService(db, channelService, channelSecretResolver)
	oauthService := channelplatform.NewOAuthService(db, channelService, channelSecretStore, channelSecretResolver)
	for _, provider := range []string{metaadapter.ProviderInstagram, metaadapter.ProviderFacebook} {
		client := metaadapter.NewOAuthClient(metaadapter.OAuthConfig{
			Provider: provider, AppID: cfg.Channels.MetaAppID, AppSecret: cfg.Channels.MetaAppSecret,
			GraphVersion: cfg.Channels.MetaGraphAPIVersion, AdvancedAccess: cfg.Channels.MetaAdvancedAccess,
			FacebookOAuthBaseURL: cfg.Channels.FacebookOAuthBaseURL, FacebookGraphBaseURL: cfg.Channels.WhatsAppGraphBaseURL,
			InstagramOAuthBaseURL: cfg.Channels.InstagramOAuthBaseURL, InstagramAPIOAuthBaseURL: cfg.Channels.InstagramAPIOAuthBaseURL,
			InstagramGraphBaseURL: cfg.Channels.InstagramGraphBaseURL,
		}, nil)
		if !cfg.ControlledBeta && client.Enabled() {
			oauthService.RegisterClient(client)
		}
	}
	tikTokOAuthClient := tiktokadapter.NewOAuthClient(tiktokadapter.OAuthConfig{ClientKey: cfg.Channels.TikTokClientKey, ClientSecret: cfg.Channels.TikTokClientSecret, AuthorizeURL: cfg.Channels.TikTokAuthorizeURL, APIBaseURL: cfg.Channels.TikTokAPIBaseURL, VerifiedAccess: cfg.Channels.TikTokVerifiedAccess}, nil)
	if !cfg.ControlledBeta && tikTokOAuthClient.Enabled() {
		oauthService.RegisterClient(tikTokOAuthClient)
	}
	whatsAppService := whatsappadapter.NewService(db, channelService, channelSecretResolver, channelSecretStore)
	whatsAppService.ConfigureFlows(whatsappadapter.FlowConfig{Enabled: cfg.Channels.WhatsAppFlowsEnabled, TestWABAID: cfg.Channels.WhatsAppFlowsTestWABAID, TestPhoneID: cfg.Channels.WhatsAppFlowsTestPhoneID, GraphBaseURL: cfg.Channels.WhatsAppGraphBaseURL}, nil)
	whatsAppService.ConfigureWebhookPublicBaseURL(cfg.Channels.WhatsAppWebhookPublicBaseURL)
	whatsAppService.ConfigureEmbeddedSignup(whatsappadapter.EmbeddedSignupConfig{
		AppID: cfg.Channels.MetaAppID, AppSecret: cfg.Channels.MetaAppSecret,
		ConfigurationID:    cfg.Channels.MetaEmbeddedConfigurationID,
		SandboxWABAID:      cfg.Channels.MetaSignupSandboxWABAID,
		SandboxPhoneID:     cfg.Channels.MetaSignupSandboxPhoneID,
		GraphAPIVersion:    cfg.Channels.MetaGraphAPIVersion,
		WebhookVerifyToken: cfg.Channels.MetaWebhookVerifyToken,
	}, whatsappadapter.NewMetaGraphClient(cfg.Channels.WhatsAppGraphBaseURL, cfg.Channels.MetaAppID, cfg.Channels.MetaAppSecret, cfg.Channels.MetaGraphAPIVersion, nil))
	whatsAppAdapter := whatsappadapter.NewAdapter(whatsAppService, channelService, cfg.Channels.WhatsAppGraphBaseURL, nil, cfg.Channels.WhatsAppSignatureBypass)
	if len(cfg.Channels.WhatsAppTesterNumbers) > 0 {
		whatsAppAdapter.RestrictToTesters(cfg.Channels.WhatsAppTesterNumbers)
	}
	instagramAdapter := metaadapter.NewMessagingAdapter(metaadapter.ProviderInstagram, metaService, channelService, cfg.Channels.InstagramGraphBaseURL, cfg.Channels.MetaGraphAPIVersion, cfg.Channels.MetaAppSecret, nil)
	facebookAdapter := metaadapter.NewMessagingAdapter(metaadapter.ProviderFacebook, metaService, channelService, cfg.Channels.WhatsAppGraphBaseURL, cfg.Channels.MetaGraphAPIVersion, cfg.Channels.MetaAppSecret, nil)
	commerceService.ConfigurePaymentWebhooks(cfg.Payment.PaystackSecret)
	if key, err := core.DecodePaymentSecretKey(cfg.Payment.SecretEncryptionKey); err != nil {
		log.Error("invalid payment secret encryption key", "error", err)
		os.Exit(1)
	} else if len(key) > 0 {
		store, err := core.NewEncryptedPaymentSecretStore(db, key, "v1")
		if err != nil {
			log.Error("failed to configure payment secret store", "error", err)
			os.Exit(1)
		}
		commerceService.ConfigurePaymentSecretStore(store)
	}
	jobService := jobs.NewService(db, log)
	commerceService.ConfigureJobs(jobService)
	mailer, err := email.NewSender(cfg.Email.Mode, cfg.Email.SMTPHost, cfg.Email.SMTPPort, cfg.Email.SMTPUser, cfg.Email.SMTPPass, cfg.Email.From, cfg.Email.FromName, cfg.Email.TLSMode, log)
	if err != nil {
		log.Error("failed to configure email sender", "error", err)
		os.Exit(1)
	}
	log.Info("email sender ready", "mode", cfg.Email.Mode, "host", cfg.Email.SMTPHost, "from", cfg.Email.From)
	commerceService.ConfigureNotifications(mailer, cfg.Email.AppBaseURL, log)
	botService := bot.NewService(db)
	botService.ConfigureJobs(jobService)
	runtimeService := runtimeengine.NewService(db, commerceService, log)
	runtimeService.ConfigureJobs(jobService)
	runtimeService.RegisterChannelSender("whatsapp", runtimeengine.NewCapabilityAwareAdapterChannelSender(whatsAppAdapter, channelService))
	var metaHandler *metaadapter.Handler
	if cfg.ControlledBeta {
		runtimeService.RestrictToWhatsApp()
		oauthService = nil
	} else {
		runtimeService.RegisterChannelSender("instagram", runtimeengine.NewCapabilityAwareAdapterChannelSender(instagramAdapter, channelService))
		runtimeService.RegisterChannelSender("facebook", runtimeengine.NewCapabilityAwareAdapterChannelSender(facebookAdapter, channelService))
		metaHandler = metaadapter.NewHandler(metaService, channelService, runtimeService, cfg.Channels.MetaWebhookVerifyToken, instagramAdapter, facebookAdapter)
	}

	aiModel := cfg.AI.Model
	if aiModel == "" {
		aiModel = cfg.AI.OllamaChatModel
	}
	aiProvider := aiprovider.ChatProvider(aiprovider.NewOllamaChatProvider(cfg.AI.OllamaBaseURL, aiModel))
	if strings.EqualFold(strings.TrimSpace(cfg.AI.Provider), "groq") {
		groqModel := cfg.AI.Model
		if groqModel == "" {
			groqModel = cfg.AI.GroqModel
		}
		aiProvider = aiprovider.NewGroqChatProvider(cfg.AI.GroqAPIKey, cfg.AI.GroqBaseURL, groqModel)
	}
	if strings.EqualFold(strings.TrimSpace(cfg.AI.Provider), "vercel_gateway") {
		aiProvider = aiprovider.NewGatewayChatProvider(cfg.AI.GatewayAPIKey, cfg.AI.GatewayBaseURL, cfg.AI.GatewayModel)
	}
	assistantProvider := func(model string) aiprovider.ChatProvider {
		primary := aiprovider.NewGatewayChatProvider(cfg.AI.GatewayAPIKey, cfg.AI.GatewayBaseURL, model)
		if cfg.AI.AssistantFallbackModel == "" || cfg.AI.AssistantFallbackModel == model {
			return primary
		}
		primary.FailFastOnRateLimit = true
		return &aiprovider.FallbackChatProvider{Primary: primary, Fallback: aiprovider.NewGatewayChatProvider(cfg.AI.GatewayAPIKey, cfg.AI.GatewayBaseURL, cfg.AI.AssistantFallbackModel)}
	}
	assistantService := assistant.NewService(db, commerceService,
		assistantProvider(cfg.AI.AssistantModel),
		assistantProvider(cfg.AI.AssistantImportModel),
		assistant.Options{Model: cfg.AI.AssistantModel, ImportModel: cfg.AI.AssistantImportModel, Mock: cfg.AI.AssistantMock, MonthlyLimitUSD: cfg.AI.AssistantMonthlyLimitUSD, HourlyImportLimit: cfg.AI.AssistantHourlyImportLimit})
	aiService := ai.NewService(db, commerceService, aiProvider, cfg.AI.MaxToolCalls)
	var embeddingProvider ai.EmbeddingProvider
	embeddingsEnabled := cfg.AI.EmbeddingsEnabled
	switch strings.ToLower(strings.TrimSpace(cfg.AI.EmbeddingProvider)) {
	case "local_hash":
		embeddingProvider = ai.NewHashEmbeddingProvider(cfg.AI.EmbeddingModel, cfg.AI.EmbeddingDimensions)
	case "ollama":
		embeddingProvider = ai.NewOllamaEmbeddingProvider(cfg.AI.EmbeddingBaseURL, cfg.AI.EmbeddingModel, cfg.AI.EmbeddingDimensions)
	default:
		embeddingsEnabled = false
	}
	botService.ConfigureKnowledgeEmbeddings(embeddingsEnabled)
	aiService.ConfigureEmbeddings(embeddingProvider, ai.EmbeddingOptions{
		Enabled:               embeddingsEnabled,
		VectorSearchEnabled:   embeddingsEnabled && cfg.AI.VectorSearchEnabled,
		Model:                 cfg.AI.EmbeddingModel,
		Dimensions:            cfg.AI.EmbeddingDimensions,
		VectorSearchThreshold: cfg.AI.VectorSearchThreshold,
	})
	runtimeService.ConfigureAIInbound(func(ctx context.Context, session runtimeengine.ConversationSession, text string) (runtimeengine.AIInboundResponse, error) {
		reply, variables, err := aiService.RuntimeReply(ctx, session, text)
		return runtimeengine.AIInboundResponse{Reply: reply, Variables: variables}, err
	})
	fieldService := fieldservice.NewService(db, commerceService, log)
	fieldService.ConfigureJobs(jobService)
	fieldService.ConfigureDispatcher(runtimeService)
	runtimeService.RegisterFieldService(fieldService)
	runtimeService.ConfigureHandoffInbound(func(ctx context.Context, organizationID, sessionID uuid.UUID, text string) (bool, string, error) {
		return fieldService.HandleHandoffInbound(ctx, organizationID, sessionID, text)
	})
	commerceService.ConfigureAfterPaymentPaid(fieldService.OnPaymentPaid)
	commerceService.ConfigureAfterPaymentPaid(runtimeService.OnPaymentPaid)
	jobService.Register(jobs.JobTypeChannelOutbound, runtimeService.ProcessOutboundJob)
	jobService.Register(jobs.JobTypeNotificationDelivery, runtimeService.ProcessNotificationJob)
	jobService.Register(jobs.JobTypeServiceDispatchTimeout, fieldService.ProcessDispatchTimeout)
	if embeddingsEnabled {
		jobService.Register(jobs.JobTypeKnowledgeEmbedding, aiService.ProcessKnowledgeEmbeddingJob)
		jobService.Register(jobs.JobTypeKnowledgeEmbeddingBatch, aiService.ProcessKnowledgeEmbeddingBatchJob)
		mode, reason := aiService.DetectVectorSearchMode(ctx)
		log.Info("knowledge embeddings enabled", "provider", cfg.AI.EmbeddingProvider, "model", cfg.AI.EmbeddingModel, "dimensions", cfg.AI.EmbeddingDimensions, "vector_search", cfg.AI.VectorSearchEnabled, "vector_mode", mode, "reason", reason)
		if pinger, ok := embeddingProvider.(interface{ Ping(context.Context) error }); ok {
			go func() {
				pingCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
				defer cancel()
				if err := pinger.Ping(pingCtx); err != nil {
					log.Warn("embedding provider is not reachable yet; knowledge stays pending until it is", "error", err)
					return
				}
				log.Info("embedding provider reachable", "provider", cfg.AI.EmbeddingProvider)
			}()
		}
		aiService.StartKnowledgeEmbeddingBackfill(ctx, 10*time.Minute, log.Info)
	}
	jobService.Start(ctx, 2*time.Second, 25)

	// The field-service pilot tenant is seeded only when explicitly enabled. The
	// seed is idempotent, is scoped to its own organization, and never touches
	// another tenant's data. A failure here must not stop the API from serving.
	if cfg.FieldService.SeedDemo {
		// The sample history the demo tenant ships with (paid booking fees,
		// settled quotes) has to be produced without moving real money, so the
		// seeder runs against its own commerce service backed by the safe test
		// provider. Live traffic keeps using the configured provider.
		seedCommerce := core.NewService(db, core.SafeTestProvider{})
		seedField := fieldservice.NewService(db, seedCommerce, log)
		seedCommerce.ConfigureAfterPaymentPaid(seedField.OnPaymentPaid)
		result, err := fieldservice.SeedDemo(ctx, db, seedCommerce, botService, seedField, fieldservice.SeedOptions{
			Password:          cfg.FieldService.DemoPassword,
			ProviderPortalURL: cfg.FieldService.ProviderPortalURL,
		})
		if err != nil {
			log.Error("field service demo seed failed", "error", err)
		} else {
			log.Info("field service demo tenant ready",
				"organization_id", result.OrganizationID,
				"owner_email", result.OwnerEmail,
				"password_source", passwordSource(cfg.FieldService.DemoPassword))
			if count, cleanupErr := commerceService.SkipUndeliverableNotifications(ctx, result.OrganizationID); cleanupErr != nil {
				log.Warn("failed to close undeliverable demo notifications", "organization_id", result.OrganizationID, "error", cleanupErr)
			} else if count > 0 {
				log.Info("closed undeliverable demo notifications", "organization_id", result.OrganizationID, "count", count)
			}
		}
	}
	if cfg.FieldService.PilotSeedProfile != "" {
		if cfg.FieldService.PilotPassword == "" {
			log.Error("field service pilot seed skipped", "error", "FIELD_SERVICE_PILOT_PASSWORD is required")
		} else if profile, profileErr := fieldservice.LoadSeedProfile(cfg.FieldService.PilotSeedProfile); profileErr != nil {
			log.Error("field service pilot profile failed", "error", profileErr)
		} else {
			seedCommerce := core.NewService(db, core.SafeTestProvider{})
			seedField := fieldservice.NewService(db, seedCommerce, log)
			seedCommerce.ConfigureAfterPaymentPaid(seedField.OnPaymentPaid)
			result, seedErr := fieldservice.SeedTenant(ctx, db, seedCommerce, botService, seedField, profile, fieldservice.SeedOptions{
				Password: cfg.FieldService.PilotPassword, ProviderPortalURL: cfg.FieldService.ProviderPortalURL,
			})
			if seedErr != nil {
				log.Error("field service pilot seed failed", "profile", cfg.FieldService.PilotSeedProfile, "error", seedErr)
			} else {
				log.Info("field service pilot tenant ready",
					"organization_id", result.OrganizationID, "owner_email", result.OwnerEmail,
					"providers", result.ProviderCount, "pools", result.PoolCount,
					"bot_status", result.BotStatus, "channel_status", result.ChannelStatus,
					"password_source", "FIELD_SERVICE_PILOT_PASSWORD")
				if count, cleanupErr := commerceService.SkipUndeliverableNotifications(ctx, result.OrganizationID); cleanupErr != nil {
					log.Warn("failed to close undeliverable pilot notifications", "organization_id", result.OrganizationID, "error", cleanupErr)
				} else if count > 0 {
					log.Info("closed undeliverable pilot notifications", "organization_id", result.OrganizationID, "count", count)
				}
			}
		}
	}

	app := httpapi.New(httpapi.Dependencies{
		Config:       cfg,
		Logger:       log,
		DB:           sqlDB,
		TokenManager: tokenManager,
		Mailer:       mailer,
		AuthService:  googleAuthService(userRepo, tokenManager, cfg.GoogleOAuthClientID),
		SessionRoles: userRepo,
		OrgHandler:   organization.NewHandler(orgRepo),
		Commerce:     core.NewHandler(commerceService, tokenManager),
		Channels:     channelplatform.NewHandler(channelService, oauthService),
		WhatsApp:     whatsappadapter.NewHandler(whatsAppService, channelService, whatsAppAdapter, runtimeService),
		Meta:         metaHandler,
		Bot:          bot.NewHandler(botService),
		Runtime:      runtimeengine.NewHandler(runtimeService),
		Field:        fieldservice.NewHandler(fieldService),
		AI:           ai.NewHandler(aiService),
		Assistant:    assistant.NewHandler(assistantService),
	})

	// Adopting a WhatsApp number is opt-in and idempotent. It exists because a
	// provider number is globally unique across workspaces, so a pilot tenant
	// cannot be handed a number another tenant already holds without releasing
	// it first — and this deployment's database has no public endpoint.
	if cfg.FieldService.AdoptPhoneNumberID != "" && cfg.FieldService.AdoptTargetOrgSlug != "" {
		if err := commerceService.AdoptWhatsAppNumber(ctx, core.AdoptChannelInput{
			PhoneNumberID: cfg.FieldService.AdoptPhoneNumberID,
			TargetOrgSlug: cfg.FieldService.AdoptTargetOrgSlug,
			VerifyToken:   cfg.FieldService.AdoptVerifyToken,
			BotID:         cfg.FieldService.AdoptBotID,
		}, log); err != nil {
			log.Error("whatsapp number adoption failed", "error", err)
		}
	}

	log.Info("starting ZidiCommerce API", "port", cfg.ServerPort, "env", cfg.AppEnv)
	if err := app.Listen(net.JoinHostPort(cfg.ServerHost, cfg.ServerPort)); err != nil {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// passwordSource reports where the demo password came from without ever putting
// the password itself into the logs.
func passwordSource(configured string) string {
	if configured != "" {
		return "FIELD_SERVICE_DEMO_PASSWORD"
	}
	return "built-in development default"
}

func googleAuthService(users auth.UserReader, tokens *auth.TokenManager, clientIDs string) *auth.Service {
	service := auth.NewService(users, tokens)
	if len(auth.GoogleClientIDs(clientIDs)) > 0 {
		service.WithGoogleVerifier(auth.NewGoogleVerifier(clientIDs))
	}
	return service
}
