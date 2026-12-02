package assistant

import (
	"encoding/json"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
)

type Handler struct{ service *Service }

func NewHandler(s *Service) *Handler { return &Handler{service: s} }
func (h *Handler) Register(r fiber.Router) {
	r.Get("/assistant/capabilities", h.capabilities)
	r.Post("/assistant/sessions", h.createSession)
	r.Get("/assistant/sessions/:id/messages", h.messages)
	r.Post("/assistant/sessions/:id/messages", h.message)
	r.Get("/assistant/proposals/:id", h.proposal)
	r.Post("/assistant/proposals/:id/apply", h.apply)
	r.Post("/assistant/proposals/:id/reject", h.reject)
	r.Get("/assistant/usage", h.usage)
}
func actor(c *fiber.Ctx) (auth.CurrentUser, error) {
	a, err := auth.GetCurrentUser(c)
	if err != nil {
		return a, err
	}
	if a.OrganizationID == uuid.Nil {
		return a, httperror.Forbidden("An organization tenant is required")
	}
	return a, nil
}
func id(c *fiber.Ctx) (uuid.UUID, error) {
	v, e := uuid.Parse(c.Params("id"))
	if e != nil {
		return v, httperror.BadRequest("Invalid assistant ID")
	}
	return v, nil
}
func respond(c *fiber.Ctx, data any, err error) error {
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": data})
}
func (h *Handler) capabilities(c *fiber.Ctx) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"role": a.Role, "tools": Capabilities(a.Role)}})
}
func (h *Handler) createSession(c *fiber.Ctx) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	var input struct {
		Surface string `json:"surface"`
		Page    string `json:"page"`
	}
	if json.Unmarshal(c.Body(), &input) != nil {
		return httperror.BadRequest("Invalid JSON payload")
	}
	d, e := h.service.CreateSession(c.UserContext(), a, input.Surface, input.Page)
	return respond(c, d, e)
}
func (h *Handler) messages(c *fiber.Ctx) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	v, e := id(c)
	if e != nil {
		return e
	}
	d, e := h.service.Messages(c.UserContext(), a, v)
	return respond(c, d, e)
}
func (h *Handler) message(c *fiber.Ctx) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	v, e := id(c)
	if e != nil {
		return e
	}
	var input MessageInput
	if json.Unmarshal(c.Body(), &input) != nil {
		return httperror.BadRequest("Invalid JSON payload")
	}
	d, e := h.service.Chat(c.UserContext(), a, v, input)
	return respond(c, d, e)
}
func (h *Handler) proposal(c *fiber.Ctx) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	v, e := id(c)
	if e != nil {
		return e
	}
	d, e := h.service.Proposal(c.UserContext(), a, v)
	return respond(c, d, e)
}
func (h *Handler) apply(c *fiber.Ctx) error  { return h.decide(c, true) }
func (h *Handler) reject(c *fiber.Ctx) error { return h.decide(c, false) }
func (h *Handler) decide(c *fiber.Ctx, apply bool) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	v, e := id(c)
	if e != nil {
		return e
	}
	var input struct {
		Payload json.RawMessage `json:"payload"`
	}
	if len(c.Body()) > 0 && json.Unmarshal(c.Body(), &input) != nil {
		return httperror.BadRequest("Invalid JSON payload")
	}
	d, e := h.service.Decide(c.UserContext(), a, v, input.Payload, apply)
	if e != nil {
		return e
	}
	if apply {
		return c.JSON(fiber.Map{"data": fiber.Map{"proposal": d, "result": d.Result}})
	}
	return c.JSON(fiber.Map{"data": d})
}
func (h *Handler) usage(c *fiber.Ctx) error {
	a, e := actor(c)
	if e != nil {
		return e
	}
	d, e := h.service.Usage(c.UserContext(), a)
	return respond(c, d, e)
}
