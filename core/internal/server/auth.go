package server

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type tokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// Generate a JWT for the given user account
func (api *API) issueToken(account user) (string, error) {
	now := time.Now()
	claims := tokenClaims{
		Role: account.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "stone-market",
			Subject:   account.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(api.cfg.TokenTTL)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(api.cfg.JWTSecret)
}

// Authenticate the given request by checking the Authorization header JWT token
func (api *API) authenticate(r *http.Request) (user, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return user{}, false
	}

	claims := &tokenClaims{}
	token, err := jwt.ParseWithClaims(parts[1], claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return api.cfg.JWTSecret, nil
	}, jwt.WithIssuer("stone-market"), jwt.WithExpirationRequired())
	if err != nil || !token.Valid || claims.Subject == "" {
		return user{}, false
	}

	account, err := scanUser(api.db.QueryRow(r.Context(), userSelect+" WHERE id = $1", claims.Subject))
	if err != nil {
		return user{}, false
	}
	return account, true
}

// Standard user query
const userSelect = `SELECT id, username, name, email, role, phone, company, vat_number,
       website, bio, city, country, avatar_url, verified, created_at FROM users`

func scanUser(row pgx.Row) (user, error) {
	var account user
	err := row.Scan(
		&account.ID,
		&account.Username,
		&account.Name,
		&account.Email,
		&account.Role,
		&account.Phone,
		&account.Company,
		&account.VATNumber,
		&account.Website,
		&account.Bio,
		&account.City,
		&account.Country,
		&account.AvatarURL,
		&account.Verified,
		&account.CreatedAt,
	)
	return account, err
}

// Registration request payload
type registerPayload struct {
	Name     string  `json:"name"`
	Username string  `json:"username"`
	Email    string  `json:"email"`
	Password string  `json:"password"`
	Company  *string `json:"company"`
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9_-]{3,32}$`)
var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func (api *API) register(w http.ResponseWriter, r *http.Request) {
	var payload registerPayload
	if err := decodeJSON(w, r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON.")
		return
	}

	payload.Name = cleanText(payload.Name, 120)
	payload.Username = strings.ToLower(cleanText(payload.Username, 32))
	payload.Email = strings.ToLower(cleanText(payload.Email, 254))
	if len(payload.Name) < 2 || !usernamePattern.MatchString(payload.Username) ||
		!emailPattern.MatchString(payload.Email) || len(payload.Password) < 8 || len(payload.Password) > 72 {
		writeJSON(w, http.StatusBadRequest, apiError{
			Message: "One or more fields are invalid.",
			Code:    "validation_failed",
			Fields: map[string]string{
				"name":     "Enter at least 2 characters.",
				"username": "Use 3-32 letters, numbers, underscores or hyphens.",
				"email":    "Enter a valid email address.",
				"password": "Use a password between 8 and 72 bytes.",
			},
		})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(payload.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to create account.")
		return
	}
	id, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to create account.")
		return
	}

	var account user
	account, err = scanUser(api.db.QueryRow(r.Context(), `
		INSERT INTO users (id, username, email, password_hash, name, company)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, username, name, email, role, phone, company, vat_number,
		          website, bio, city, country, avatar_url, verified, created_at`,
		id, payload.Username, payload.Email, string(hash), payload.Name, payload.Company,
	))
	if err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "username_taken", "Username or email is already registered.")
			return
		}
		api.logger.Error("register user", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to create account.")
		return
	}
	writeJSON(w, http.StatusCreated, account)
}

// Login request payload
type loginPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Create a new session for the given user
func (api *API) createSession(w http.ResponseWriter, r *http.Request) {
	var payload loginPayload
	if err := decodeJSON(w, r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON.")
		return
	}
	payload.Username = strings.ToLower(strings.TrimSpace(payload.Username))

	var account user
	var passwordHash string
	err := api.db.QueryRow(r.Context(), userSelect+" WHERE username = $1", payload.Username).Scan(
		&account.ID,
		&account.Username,
		&account.Name,
		&account.Email,
		&account.Role,
		&account.Phone,
		&account.Company,
		&account.VATNumber,
		&account.Website,
		&account.Bio,
		&account.City,
		&account.Country,
		&account.AvatarURL,
		&account.Verified,
		&account.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "Wrong username or password.")
			return
		}
		api.logger.Error("load login account", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to start session.")
		return
	}
	err = api.db.QueryRow(r.Context(), "SELECT password_hash FROM users WHERE id = $1", account.ID).Scan(&passwordHash)
	if err != nil {
		api.logger.Error("load password hash", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to start session.")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(payload.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Wrong username or password.")
		return
	}

	encoded, err := api.issueToken(account)
	if err != nil {
		api.logger.Error("sign session token", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to start session.")
		return
	}
	writeJSON(w, http.StatusOK, authResponse{Token: encoded, User: account})
}

// Delete the current session
func (api *API) deleteSession(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// Get the currently authenticated user
func (api *API) getCurrentUser(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, authenticatedUser(r))
}

// Update user request payload
type updateUserPayload struct {
	Name      *string `json:"name"`
	Phone     *string `json:"phone"`
	Company   *string `json:"company"`
	VATNumber *string `json:"vatNumber"`
	Website   *string `json:"website"`
	Bio       *string `json:"bio"`
	City      *string `json:"city"`
	Country   *string `json:"country"`
}

// Update the currently authenticated user
func (api *API) updateCurrentUser(w http.ResponseWriter, r *http.Request) {
	var payload updateUserPayload
	if err := decodeJSON(w, r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON.")
		return
	}
	account := authenticatedUser(r)
	if payload.Name != nil {
		name := cleanText(*payload.Name, 120)
		if len(name) < 2 {
			writeError(w, http.StatusBadRequest, "validation_failed", "Name must contain at least 2 characters.")
			return
		}
		account.Name = name
	}
	if payload.Phone != nil {
		account.Phone = optionalText(*payload.Phone, 40)
	}
	if payload.Company != nil {
		account.Company = optionalText(*payload.Company, 160)
	}
	if payload.VATNumber != nil {
		account.VATNumber = optionalText(*payload.VATNumber, 40)
	}
	if payload.Website != nil {
		account.Website = optionalText(*payload.Website, 300)
	}
	if payload.Bio != nil {
		account.Bio = optionalText(*payload.Bio, 1200)
	}
	if payload.City != nil {
		account.City = optionalText(*payload.City, 100)
	}
	if payload.Country != nil {
		account.Country = optionalText(strings.ToUpper(*payload.Country), 2)
	}

	updated, err := scanUser(api.db.QueryRow(r.Context(), `
		UPDATE users SET name=$2, phone=$3, company=$4, vat_number=$5, website=$6,
		       bio=$7, city=$8, country=$9
		WHERE id=$1
		RETURNING id, username, name, email, role, phone, company, vat_number,
		          website, bio, city, country, avatar_url, verified, created_at`,
		account.ID, account.Name, account.Phone, account.Company, account.VATNumber,
		account.Website, account.Bio, account.City, account.Country,
	))
	if err != nil {
		api.logger.Error("update user profile", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to update profile.")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// Return a pointer to the cleaned text, or nil if empty
func optionalText(value string, max int) *string {
	value = cleanText(value, max)
	if value == "" {
		return nil
	}
	return &value
}

// Check if an error is a unique constraint violation in the database
func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23505"
}
