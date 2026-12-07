package httpapi

import (
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/assistant"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform"
	metaadapter "github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform/meta"
	whatsappadapter "github.com/hidenkeys/zidicommerce/apps/api/internal/channelplatform/whatsapp"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/config"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/email"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/fieldservice"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	runtimeengine "github.com/hidenkeys/zidicommerce/apps/api/internal/runtime"
)

type Dependencies struct {
	Mailer       email.Sender
	Config       config.Config
	Logger       *slog.Logger
	DB           *sql.DB
	TokenManager *auth.TokenManager
	AuthService  *auth.Service
	SessionRoles auth.SessionRoleReader
	OrgHandler   *organization.Handler
	Commerce     *core.Handler
	Channels     *channelplatform.Handler
	WhatsApp     *whatsappadapter.Handler
	Meta         *metaadapter.Handler
	Bot          *bot.Handler
	Runtime      *runtimeengine.Handler
	Field        *fieldservice.Handler
	Assistant    *assistant.Handler
	AI           *ai.Handler
}

func New(deps Dependencies) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:      deps.Config.AppName,
		BodyLimit:    15 * 1024 * 1024,
		ErrorHandler: apiErrorHandler,
	})

	app.Use(requestLogger(deps.Logger))
	app.Use(cors.New(cors.Config{
		AllowOrigins: deps.Config.CORSOrigins,
		AllowHeaders: "Origin, Content-Type, Accept, Authorization, X-Request-ID",
		AllowMethods: "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		MaxAge:       86400,
	}))
	app.Get("/health", healthHandler(deps.DB))

	v1 := app.Group("/v1")
	v1.Post("/auth/login", loginHandler(deps.AuthService))
	registerRecovery(v1, deps)
	registerGoogle(v1, deps.AuthService, deps.Config.GoogleOAuthClientID)
	v1.Post("/auth/register", registerHandler(deps.AuthService))
	deps.Commerce.RegisterPublic(v1)
	if deps.WhatsApp != nil {
		deps.WhatsApp.RegisterPublic(v1)
	} else {
		deps.Runtime.RegisterPublic(v1)
	}
	if deps.Meta != nil {
		deps.Meta.RegisterPublic(v1)
	}

	protected := v1.Group("", auth.Middleware(deps.TokenManager, deps.SessionRoles))
	protected.Get("/auth/me", meHandler(deps.DB))

	protected.Get("/organizations/current", deps.OrgHandler.Current)
	deps.Commerce.Register(protected)
	if deps.Assistant != nil {
		deps.Assistant.Register(protected)
	}
	if deps.Channels != nil {
		deps.Channels.Register(protected)
	}
	if deps.WhatsApp != nil {
		deps.WhatsApp.RegisterProtected(protected)
	}
	deps.Bot.Register(protected)
	deps.Runtime.Register(protected)
	if deps.AI != nil {
		deps.AI.Register(protected)
	}
	if deps.Field != nil {
		deps.Field.Register(protected)
	}

	return app
}

func apiErrorHandler(c *fiber.Ctx, err error) error {
	if e, ok := err.(*fiber.Error); ok {
		if e.Code == 404 {
			return httperror.Handler(c, httperror.New(404, "NOT_FOUND", "Not found"))
		}
		if e.Code < 500 {
			return httperror.Handler(c, httperror.New(e.Code, "BAD_REQUEST", e.Message))
		}
	}
	var apiErr httperror.APIError
	if errors.As(err, &apiErr) {
		return httperror.Handler(c, err)
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "unique") || strings.Contains(message, "duplicate key") {
		text := "A record with these values already exists"
		if strings.Contains(message, "stores") {
			text = "A store with this code already exists"
		}
		if strings.Contains(message, "categor") {
			text = "A category with this slug already exists"
		}
		if strings.Contains(message, "products") {
			text = "A product with this slug already exists"
		}
		return httperror.Handler(c, httperror.Conflict(text))
	}
	if strings.Contains(message, "foreign key") || strings.Contains(message, "check constraint") {
		return httperror.Handler(c, httperror.BadRequest("Invalid field value"))
	}
	return httperror.Handler(c, err)
}
