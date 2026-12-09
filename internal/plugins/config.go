package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/records"
)

// EnvName nama variabel lingkungan untuk satu pengaturan plugin:
// KANCIL_PLUGIN_<PLUGIN>_<KEY>, huruf besar, "-" dan "." menjadi "_". Mis. plugin "otp-whatsapp"
// pengaturan "api_key" → KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY.
func EnvName(plugin, key string) string {
	r := strings.NewReplacer("-", "_", ".", "_")
	return "KANCIL_PLUGIN_" + strings.ToUpper(r.Replace(plugin)) + "_" + strings.ToUpper(r.Replace(key))
}

// Setting membaca satu pengaturan plugin. Variabel lingkungan (EnvName) diutamakan. Pengaturan
// yang dideklarasikan Secret oleh plugin yang dimuat (SettingSpec.Secret) HANYA dibaca dari
// environment, tidak pernah dari database. Selain itu, bila environment kosong, dibaca dari
// _plugins.config (nilai teks, angka, atau boolean dikembalikan sebagai teks). ok=false bila tidak
// diisi sama sekali.
func Setting(ctx context.Context, db records.DB, plugin, key string) (value string, ok bool, err error) {
	if v, ok := EnvSetting(plugin, key); ok {
		return v, true, nil
	}
	if isSecretSetting(plugin, key) {
		return "", false, nil
	}
	rows, err := db.Query(ctx, `SELECT config ->> $2 FROM _plugins WHERE name = $1`, plugin, key)
	if err != nil {
		return "", false, fmt.Errorf("baca pengaturan %s/%s: %w", plugin, key, err)
	}
	defer rows.Close()
	if rows.Next() {
		var v *string
		if err := rows.Scan(&v); err != nil {
			return "", false, err
		}
		if v != nil && strings.TrimSpace(*v) != "" {
			return strings.TrimSpace(*v), true, nil
		}
	}
	return "", false, rows.Err()
}
