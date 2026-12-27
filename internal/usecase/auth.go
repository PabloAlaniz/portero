package usecase

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// ErrBadCredentials indica email o contraseña incorrectos (sin decir cuál).
var ErrBadCredentials = errors.New("email o contraseña incorrectos")

// ErrNotFound indica que el registro no existe o no es del usuario.
var ErrNotFound = ports.ErrNotFound

// SessionTTL es la duración de una sesión.
const SessionTTL = 30 * 24 * time.Hour

// Auth gestiona usuarios y sesiones.
type Auth struct {
	users    ports.UserRepo
	sessions ports.SessionRepo
	hasher   ports.PasswordHasher
	clock    ports.Clock
	// dummyHash se verifica cuando el email no existe, para que el tiempo de
	// respuesta no revele qué emails tienen cuenta. Se calcula la primera vez
	// que hace falta (cuesta lo mismo que un login).
	dummyOnce sync.Once
	dummyHash string
}

// NewAuth construye el caso de uso.
func NewAuth(users ports.UserRepo, sessions ports.SessionRepo, hasher ports.PasswordHasher, clock ports.Clock) (*Auth, error) {
	return &Auth{users: users, sessions: sessions, hasher: hasher, clock: clock}, nil
}

// burnTime verifica la contraseña contra un hash que no es de nadie.
func (a *Auth) burnTime(password string) {
	a.dummyOnce.Do(func() { a.dummyHash, _ = a.hasher.Hash("contraseña-que-no-es-de-nadie") })
	_ = a.hasher.Verify(a.dummyHash, password)
}

// CreateUser da de alta un usuario.
func (a *Auth) CreateUser(ctx context.Context, email, name, password string, role domain.Role) (domain.User, error) {
	email, err := domain.NormalizeEmail(email)
	if err != nil {
		return domain.User{}, err
	}
	if err := domain.ValidatePassword(password); err != nil {
		return domain.User{}, err
	}
	if role != domain.RoleAdmin && role != domain.RoleUser {
		return domain.User{}, fmt.Errorf("%w: rol %q", domain.ErrInvalidUser, role)
	}
	h, err := a.hasher.Hash(password)
	if err != nil {
		return domain.User{}, err
	}
	return a.users.CreateUser(ctx, domain.User{Email: email, Name: name, Role: role, CreatedAt: a.clock.Now()}, h)
}

// Login verifica las credenciales y abre una sesión. Devuelve el token para
// la cookie (solo se guarda su hash).
func (a *Auth) Login(ctx context.Context, email, password, userAgent string) (string, domain.Session, domain.User, error) {
	var s domain.Session
	email, err := domain.NormalizeEmail(email)
	if err != nil {
		a.burnTime(password)
		return "", s, domain.User{}, ErrBadCredentials
	}
	u, hash, ok, err := a.users.UserByEmail(ctx, email)
	if err != nil {
		return "", s, u, err
	}
	if !ok {
		a.burnTime(password)
		return "", s, u, ErrBadCredentials
	}
	if a.hasher.Verify(hash, password) != nil || !u.Active() {
		return "", s, domain.User{}, ErrBadCredentials
	}
	token, err := randomToken()
	if err != nil {
		return "", s, u, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", s, u, err
	}
	now := a.clock.Now()
	s = domain.Session{UserID: u.ID, CSRF: csrf, CreatedAt: now, ExpiresAt: now.Add(SessionTTL)}
	if err := a.sessions.CreateSession(ctx, HashToken(token), s, userAgent); err != nil {
		return "", s, u, err
	}
	return token, s, u, nil
}

// Authenticate devuelve la sesión vigente del token. ok=false si no hay.
func (a *Auth) Authenticate(ctx context.Context, token string) (domain.Session, domain.User, bool, error) {
	if token == "" || len(token) > 100 {
		return domain.Session{}, domain.User{}, false, nil
	}
	return a.sessions.SessionUser(ctx, HashToken(token), a.clock.Now())
}

// Logout cierra la sesión del token.
func (a *Auth) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return a.sessions.DeleteSession(ctx, HashToken(token))
}

// Users lista los usuarios.
func (a *Auth) Users(ctx context.Context) ([]domain.User, error) { return a.users.Users(ctx) }

// byEmail busca un usuario por email.
func (a *Auth) byEmail(ctx context.Context, email string) (domain.User, error) {
	email, err := domain.NormalizeEmail(email)
	if err != nil {
		return domain.User{}, err
	}
	u, _, ok, err := a.users.UserByEmail(ctx, email)
	if err != nil {
		return u, err
	}
	if !ok {
		return u, fmt.Errorf("%w: el usuario %s", ErrNotFound, email)
	}
	return u, nil
}

// SetPassword cambia la contraseña y cierra todas las sesiones del usuario.
func (a *Auth) SetPassword(ctx context.Context, email, password string) error {
	if err := domain.ValidatePassword(password); err != nil {
		return err
	}
	u, err := a.byEmail(ctx, email)
	if err != nil {
		return err
	}
	h, err := a.hasher.Hash(password)
	if err != nil {
		return err
	}
	if err := a.users.SetPassword(ctx, u.ID, h); err != nil {
		return err
	}
	return a.sessions.DeleteUserSessions(ctx, u.ID)
}

// SetDisabled desactiva (y cierra las sesiones) o reactiva un usuario.
func (a *Auth) SetDisabled(ctx context.Context, email string, disabled bool) error {
	u, err := a.byEmail(ctx, email)
	if err != nil {
		return err
	}
	if err := a.users.SetDisabled(ctx, u.ID, disabled, a.clock.Now()); err != nil {
		return err
	}
	if disabled {
		return a.sessions.DeleteUserSessions(ctx, u.ID)
	}
	return nil
}

// SetRole cambia el rol de un usuario.
func (a *Auth) SetRole(ctx context.Context, email string, role domain.Role) error {
	u, err := a.byEmail(ctx, email)
	if err != nil {
		return err
	}
	return a.users.SetRole(ctx, u.ID, role)
}

// PurgeSessions borra las sesiones vencidas.
func (a *Auth) PurgeSessions(ctx context.Context) (int, error) {
	return a.sessions.PurgeSessions(ctx, a.clock.Now())
}

// HashToken es el hash con el que se guarda un token de sesión.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SavedSearches gestiona las búsquedas guardadas de cada usuario: todas las
// operaciones van acotadas al dueño.
type SavedSearches struct {
	repo  ports.SavedSearchRepo
	clock ports.Clock
}

// NewSavedSearches construye el caso de uso.
func NewSavedSearches(repo ports.SavedSearchRepo, clock ports.Clock) *SavedSearches {
	return &SavedSearches{repo: repo, clock: clock}
}

// Save crea (ID 0) o actualiza una búsqueda del usuario.
func (s *SavedSearches) Save(ctx context.Context, userID int64, in domain.SavedSearch) (int64, error) {
	in.UserID, in.Filter = userID, in.Filter.Normalize()
	if err := in.Validate(); err != nil {
		return 0, err
	}
	now := s.clock.Now()
	if in.ID == 0 {
		in.CreatedAt = now
		return s.repo.CreateSearch(ctx, in)
	}
	in.UpdatedAt = now
	if err := s.repo.UpdateSearch(ctx, in); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return in.ID, nil
}

// Get devuelve una búsqueda del usuario (ErrNotFound si es de otro).
func (s *SavedSearches) Get(ctx context.Context, userID, id int64) (domain.SavedSearch, error) {
	ss, ok, err := s.repo.Search(ctx, userID, id)
	if err == nil && !ok {
		err = ErrNotFound
	}
	return ss, err
}

// List devuelve las búsquedas del usuario.
func (s *SavedSearches) List(ctx context.Context, userID int64) ([]domain.SavedSearch, error) {
	return s.repo.Searches(ctx, userID)
}

// Delete borra una búsqueda del usuario.
func (s *SavedSearches) Delete(ctx context.Context, userID, id int64) error {
	if err := s.repo.DeleteSearch(ctx, userID, id); err != nil {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return nil
}
