package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type UserIdentity struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	Email          string
	PasswordHash   string
	Role           authz.Role
	Status         string
}

type UserReader interface {
	FindByEmail(ctx context.Context, email string) (UserIdentity, error)
}

type UserWriter interface {
	UserReader
	CreateUser(ctx context.Context, input RegisterInput, passwordHash string) (UserIdentity, error)
}

type RegisterInput struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type Service struct {
	google GoogleTokenVerifier
	users  UserReader
	tokens *TokenManager
}

func NewService(users UserReader, tokens *TokenManager) *Service {
	return &Service{users: users, tokens: tokens}
}

func (s *Service) Login(ctx context.Context, email string, password string) (string, UserIdentity, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || strings.TrimSpace(password) == "" {
		return "", UserIdentity{}, httperror.BadRequest("Email and password are required")
	}

	user, err := s.users.FindByEmail(ctx, email)
	if err != nil {
		return "", UserIdentity{}, httperror.Unauthorized("Invalid email or password")
	}
	if user.Status != "active" {
		return "", UserIdentity{}, httperror.Forbidden("User account is not active")
	}
	if !PasswordMatches(user.PasswordHash, password) {
		return "", UserIdentity{}, httperror.Unauthorized("Invalid email or password")
	}

	token, err := s.tokens.Issue(user.ID, user.OrganizationID, user.Role)
	if err != nil {
		return "", UserIdentity{}, err
	}
	return token, user, nil
}

func (s *Service) Register(ctx context.Context, input RegisterInput) (string, UserIdentity, error) {
	email := strings.TrimSpace(strings.ToLower(input.Email))
	password := input.Password
	if email == "" || len(strings.TrimSpace(password)) < 8 {
		return "", UserIdentity{}, httperror.BadRequest("Email and a password of at least 8 characters are required")
	}
	parsed, parseErr := mail.ParseAddress(email)
	_, domain, hasAt := strings.Cut(email, "@")
	if parseErr != nil || parsed.Address != email || !hasAt || !strings.Contains(domain, ".") {
		return "", UserIdentity{}, httperror.BadRequest("Enter a valid email address")
	}
	input.FirstName = strings.TrimSpace(input.FirstName)
	input.LastName = strings.TrimSpace(input.LastName)
	if utf8.RuneCountInString(input.FirstName) > 100 || utf8.RuneCountInString(input.LastName) > 100 {
		return "", UserIdentity{}, httperror.BadRequest("Names must be at most 100 characters")
	}
	writer, ok := s.users.(UserWriter)
	if !ok {
		return "", UserIdentity{}, httperror.Internal("Registration is not configured")
	}
	if _, err := s.users.FindByEmail(ctx, email); err == nil {
		return "", UserIdentity{}, httperror.BadRequest("A user with this email already exists")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", UserIdentity{}, err
	}
	input.Email = email
	user, err := writer.CreateUser(ctx, input, string(hash))
	if err != nil && (errors.Is(err, gorm.ErrDuplicatedKey) || (strings.Contains(strings.ToLower(err.Error()), "unique") && strings.Contains(strings.ToLower(err.Error()), "email"))) {
		return "", UserIdentity{}, httperror.BadRequest("A user with this email already exists")
	}
	if err != nil {
		return "", UserIdentity{}, err
	}
	token, err := s.tokens.Issue(user.ID, user.OrganizationID, user.Role)
	if err != nil {
		return "", UserIdentity{}, err
	}
	return token, user, nil
}

// WithGoogleVerifier injects verification; nil leaves Google sign-in disabled.
func (s *Service) WithGoogleVerifier(verifier GoogleTokenVerifier) *Service {
	s.google = verifier
	return s
}

func (s *Service) LoginWithGoogle(ctx context.Context, credential string) (string, UserIdentity, bool, error) {
	if s.google == nil {
		return "", UserIdentity{}, false, httperror.BadRequest("Google sign-in is not configured")
	}
	claims, err := s.google.Verify(ctx, credential)
	if err != nil {
		return "", UserIdentity{}, false, httperror.Unauthorized("Google sign-in could not be verified")
	}
	user, err := s.users.FindByEmail(ctx, claims.Email)
	var apiErr httperror.APIError
	if errors.As(err, &apiErr) {
		return "", UserIdentity{}, false, err
	}
	created := false
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writer, ok := s.users.(UserWriter)
		if !ok {
			return "", UserIdentity{}, false, httperror.Internal("Registration is not configured")
		}
		secret := make([]byte, 32)
		if _, err = rand.Read(secret); err != nil {
			return "", UserIdentity{}, false, err
		}
		hash, hashErr := bcrypt.GenerateFromPassword([]byte(base64.RawURLEncoding.EncodeToString(secret)), bcrypt.DefaultCost)
		if hashErr != nil {
			return "", UserIdentity{}, false, hashErr
		}
		first, last := claims.GivenName, claims.FamilyName
		names := strings.Fields(claims.Name)
		if first == "" && len(names) > 0 {
			first = names[0]
		}
		if last == "" && len(names) > 1 {
			last = strings.Join(names[1:], " ")
		}
		user, err = writer.CreateUser(ctx, RegisterInput{Email: claims.Email, FirstName: first, LastName: last}, string(hash))
		created = err == nil
	}
	if err != nil {
		return "", UserIdentity{}, false, err
	}
	if user.Status != "active" {
		return "", UserIdentity{}, false, httperror.Forbidden("User account is not active")
	}
	token, err := s.tokens.Issue(user.ID, user.OrganizationID, user.Role)
	return token, user, created, err
}

// PasswordMatches also supports legacy accounts whose passwords were trimmed at signup.
func PasswordMatches(hash, password string) bool {
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil {
		return true
	}
	trimmed := strings.TrimSpace(password)
	return trimmed != password && bcrypt.CompareHashAndPassword([]byte(hash), []byte(trimmed)) == nil
}
