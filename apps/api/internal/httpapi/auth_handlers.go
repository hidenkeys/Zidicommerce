package httpapi

import (
	"database/sql"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func loginHandler(service *auth.Service) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var req loginRequest
		if err := c.BodyParser(&req); err != nil {
			return httperror.BadRequest("Invalid login payload")
		}

		token, user, err := service.Login(c.UserContext(), req.Email, req.Password)
		if err != nil {
			return err
		}

		return c.JSON(fiber.Map{
			"data": fiber.Map{
				"access_token": token,
				"user": fiber.Map{
					"id":              user.ID,
					"organization_id": user.OrganizationID,
					"email":           user.Email,
					"role":            user.Role,
				},
			},
		})
	}
}

func registerHandler(service *auth.Service) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var req auth.RegisterInput
		if err := c.BodyParser(&req); err != nil {
			return httperror.BadRequest("Invalid registration payload")
		}

		token, user, err := service.Register(c.UserContext(), req)
		if err != nil {
			return err
		}

		return c.JSON(fiber.Map{
			"data": fiber.Map{
				"access_token": token,
				"user": fiber.Map{
					"id":              user.ID,
					"organization_id": user.OrganizationID,
					"email":           user.Email,
					"role":            user.Role,
				},
			},
		})
	}
}

func meHandler(db *sql.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		user, err := auth.GetCurrentUser(c)
		if err != nil {
			return err
		}
		data := fiber.Map{
			"id":              user.ID,
			"organization_id": user.OrganizationID,
			"role":            user.Role,
		}
		// Profile fields are for display only; a lookup failure must not break the session.
		if db != nil {
			var email, first, last sql.NullString
			if db.QueryRowContext(c.UserContext(), "SELECT email, first_name, last_name FROM users WHERE id = $1", user.ID).Scan(&email, &first, &last) == nil {
				data["email"], data["first_name"], data["last_name"] = email.String, first.String, last.String
			}
		}
		return c.JSON(fiber.Map{"data": data})
	}
}

func registerGoogle(router fiber.Router, service *auth.Service, clientIDs string) {
	router.Get("/auth/providers", googleProvidersHandler(clientIDs))
	router.Post("/auth/google", limiter.New(limiter.Config{Max: 12, Expiration: time.Minute}), func(c *fiber.Ctx) error {
		var req struct {
			Credential string `json:"credential"`
		}
		if c.BodyParser(&req) != nil {
			return httperror.BadRequest("Invalid Google sign-in payload")
		}
		token, user, created, err := service.LoginWithGoogle(c.UserContext(), req.Credential)
		if err != nil {
			return err
		}
		return c.JSON(fiber.Map{"data": fiber.Map{"access_token": token, "created": created, "user": fiber.Map{"id": user.ID, "organization_id": user.OrganizationID, "email": user.Email, "role": user.Role}}})
	})
}

func googleProvidersHandler(clientIDs string) fiber.Handler {
	ids := auth.GoogleClientIDs(clientIDs)
	clientID := ""
	if len(ids) > 0 {
		clientID = ids[0]
	}
	return func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"data": fiber.Map{"google": fiber.Map{"enabled": len(ids) > 0, "client_id": clientID}}})
	}
}
