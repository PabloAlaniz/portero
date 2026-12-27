package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/pabloalaniz/portero/internal/adapters/exporter/contribute"
	"github.com/pabloalaniz/portero/internal/config"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// sharing es el estado de una corrida que aporta a la web compartida.
type sharing struct {
	creds    contribute.Credentials
	client   *contribute.Client
	uploader *contribute.Uploader
	recorder *contribute.Recorder
}

// ContributeConfigPath devuelve el archivo de credenciales de aportante.
func ContributeConfigPath(cfg config.Config) (string, error) {
	if cfg.ContributeConfig != "" {
		return cfg.ContributeConfig, nil
	}
	return contribute.DefaultConfigPath()
}

// ContributeClient arma el cliente de la API de aportes con las
// credenciales guardadas (para `portero contribute status|flush`).
func ContributeClient(cfg config.Config, logger *slog.Logger, version string) (*contribute.Client, *contribute.Uploader, contribute.Credentials, error) {
	path, err := ContributeConfigPath(cfg)
	if err != nil {
		return nil, nil, contribute.Credentials{}, err
	}
	creds, err := contribute.LoadCredentials(path)
	if err != nil {
		return nil, nil, creds, err
	}
	cl, err := contribute.NewClient(creds.Server, creds.Key, userAgent(version))
	if err != nil {
		return nil, nil, creds, err
	}
	return cl, contribute.NewUploader(contribute.SpoolDir(path), cl, logger), creds, nil
}

func userAgent(version string) string {
	if version == "" {
		version = "dev"
	}
	return "portero/" + version
}

// EnsureContributor devuelve las credenciales guardadas o, si no hay, pide
// una clave anónima a server (cfg.ContributeServer si está vacío) y la
// guarda: aportar no requiere pasos manuales.
func EnsureContributor(ctx context.Context, cfg config.Config, server, version string) (contribute.Credentials, error) {
	path, err := ContributeConfigPath(cfg)
	if err != nil {
		return contribute.Credentials{}, err
	}
	creds, err := contribute.LoadCredentials(path)
	if err == nil && (server == "" || creds.Server == strings.TrimRight(server, "/")) {
		return creds, nil
	}
	if err != nil && !errors.Is(err, contribute.ErrNotLoggedIn) {
		return creds, err
	}
	if server == "" {
		server = cfg.ContributeServer
	}
	cl, err := contribute.NewClient(server, "", userAgent(version))
	if err != nil {
		return contribute.Credentials{}, err
	}
	key, _, err := cl.Register(ctx)
	if err != nil {
		return contribute.Credentials{}, fmt.Errorf("pidiendo la clave a %s: %w", cl.Server, err)
	}
	creds = contribute.Credentials{Server: cl.Server, Key: key, Always: creds.Always}
	return creds, contribute.SaveCredentials(path, creds)
}

// newSharing decide si esta corrida aporta: con --share o con "always" en
// las credenciales. Sin clave, --share igual aporta: la clave se pide al
// subir (Uploader.WithRegistration). No toca la red y nunca devuelve error:
// si algo falla, la corrida sigue sin aportar.
func newSharing(cfg config.Config, logger *slog.Logger) (*sharing, error) {
	if cfg.ShareDisabled {
		return nil, nil
	}
	cl, up, creds, err := ContributeClient(cfg, logger, "")
	switch {
	case errors.Is(err, contribute.ErrNotLoggedIn) && cfg.Share:
		return newAnonymousSharing(cfg, logger)
	case errors.Is(err, contribute.ErrNotLoggedIn):
		return nil, nil
	case err != nil:
		logger.Warn("aportes: esta corrida no aporta", "error", err)
		return nil, nil
	case !cfg.Share && !creds.Always:
		return nil, nil
	}
	return &sharing{creds: creds, client: cl, uploader: up, recorder: contribute.NewRecorder()}, nil
}

// newAnonymousSharing aporta sin clave todavía: la pide la primera subida.
func newAnonymousSharing(cfg config.Config, logger *slog.Logger) (*sharing, error) {
	path, err := ContributeConfigPath(cfg)
	if err != nil {
		logger.Warn("aportes: esta corrida no aporta", "error", err)
		return nil, nil
	}
	cl, err := contribute.NewClient(cfg.ContributeServer, "", userAgent(""))
	if err != nil {
		logger.Warn("aportes: esta corrida no aporta", "error", err)
		return nil, nil
	}
	up := contribute.NewUploader(contribute.SpoolDir(path), cl, logger).WithRegistration(path)
	return &sharing{creds: contribute.Credentials{Server: cl.Server}, client: cl, uploader: up, recorder: contribute.NewRecorder()}, nil
}

// Sharing indica si esta corrida aporta a la web compartida.
func (a *App) Sharing() bool { return a.share != nil }

// Identify anota el comando y la versión que van en la meta de los aportes.
func (a *App) Identify(command, version string) {
	a.command, a.version = command, version
	if a.share != nil {
		a.share.client.UserAgent = userAgent(version)
	}
}

// Share envuelve una salida local para que, si la corrida aporta, también
// escriba el aporte con los avisos de la fuente src (vacía: la fuente por
// defecto en una búsqueda, o la del primer aviso). Sin aportes devuelve out
// tal cual.
func (a *App) Share(out ports.ListingExporter, src domain.SourceID) ports.ListingExporter {
	if a.share == nil {
		return out
	}
	ex := contribute.NewExporter(contribute.Options{
		Source:   src,
		Uploader: a.share.uploader, Recorder: a.share.recorder,
		Command: a.command, ClientVersion: a.version, Logger: a.Logger,
	})
	return contribute.NewTee(out, ex, a.Logger)
}
