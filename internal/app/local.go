package app

import (
	"os"
	"path/filepath"
)

// DefaultLocalDB es la base de la web local, junto a la configuración del
// usuario (~/Library/Application Support/portero en macOS, ~/.config/portero
// en Linux, %AppData%\portero en Windows).
func DefaultLocalDB() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "portero", "portero.db"), nil
}
