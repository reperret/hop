package main

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	chunkSize    int64 = 8 << 20 // taille d'un morceau d'envoi ; Nginx accepte 10 Mo par requête
	maxText            = 1 << 20 // 1 Mo de texte par élément
	sessionTTL         = 30 * 24 * time.Hour
	pairTTL            = 5 * time.Minute
	staleUpload        = 24 * time.Hour // un envoi inachevé au-delà est abandonné
	maxLoginFail       = 10             // échecs tolérés par IP sur la fenêtre du limiteur
	maxSpaceFail       = 30             // échecs tolérés par espace, toutes IP confondues
	maxMailTo          = 20             // destinataires par envoi
	maxMailDay         = 100            // mails par espace sur 24 h glissantes
)

var bcryptCost = 12

// Config vient entièrement de l'environnement (fichier .env sur le VPS, jamais versionné).
type Config struct {
	Addr         string
	DataDir      string
	BasePath     string          // préfixe public retiré par Nginx (« /flashycopy ») : sert au cookie et aux redirections
	PublicURL    string          // URL publique complète, pour le lien d'appairage et le contrôle d'Origin
	ShortURL     string          // domaine court facultatif pour les liens /s/ (ex. https://h.example.com)
	InviteCode   string          // code fixe de secours ; vide = seules les invitations générées ouvrent la création
	Admins       map[string]bool // espaces autorisés à générer des invitations (FC_ADMINS, séparés par des virgules)
	SpaceQuota   int64
	Quotas       map[string]int64 // exceptions au quota par espace (FC_QUOTAS, « espace:Mo » séparés par des virgules)
	MaxFile      int64
	DiskReserve  int64 // place laissée libre sur le disque, partagé avec les autres sites du VPS
	CookieSecure bool
	TrustProxy   bool // X-Real-IP n'est cru que derrière Nginx
	// Envoi de liens par mail (Brevo). La clef est lue dans un FICHIER (FC_BREVO_KEY_FILE, un
	// secret Docker) et non dans l'environnement : `docker inspect` affiche les variables d'un
	// conteneur en clair. Sans clef ou sans expéditeur, l'envoi par mail est simplement absent.
	BrevoKey           string
	SMTPHost           string
	SMTPPort           int
	SMTPUser           string
	SMTPPass           string
	MailFrom           string
	MailFromName       string
	DefaultNotifyEmail string // adresse pré-remplie facultative pour les accusés mail
	DemoMode           bool   // inscription libre, quota réduit (50 Mo), TTL max 24 h, mails coupés
	origin             string
	brevoURL           string // remplacé par un faux serveur dans les tests
}

func loadConfig() (Config, error) {
	c := Config{
		Addr:               env("ADDR", ":3008"),
		DataDir:            env("DATA_DIR", "./data"),
		BasePath:           strings.TrimRight(env("BASE_PATH", ""), "/"),
		PublicURL:          strings.TrimRight(env("PUBLIC_URL", "http://127.0.0.1:3008"), "/"),
		ShortURL:           strings.TrimRight(env("SHORT_URL", ""), "/"),
		InviteCode:         env("INVITE_CODE", ""),
		SpaceQuota:         envMB("SPACE_QUOTA_MB", 4096),
		MaxFile:            envMB("MAX_FILE_MB", 4096),
		DiskReserve:        envMB("DISK_RESERVE_MB", 3072),
		CookieSecure:       env("COOKIE_SECURE", "true") == "true",
		TrustProxy:         env("TRUST_PROXY", "true") == "true",
		SMTPHost:           env("SMTP_HOST", ""),
		SMTPPort:           envInt("SMTP_PORT", 587),
		SMTPUser:           env("SMTP_USER", ""),
		SMTPPass:           env("SMTP_PASS", ""),
		MailFrom:           env("MAIL_FROM", ""),
		MailFromName:       env("MAIL_FROM_NAME", "hop"),
		DefaultNotifyEmail: env("DEFAULT_NOTIFY_EMAIL", ""),
		DemoMode:           env("DEMO", "") == "true" || env("DEMO", "") == "1",
		brevoURL:           "https://api.brevo.com/v3/smtp/email",
	}
	if b, err := os.ReadFile(env("BREVO_KEY_FILE", "/run/secrets/brevo_key")); err == nil {
		c.BrevoKey = strings.TrimSpace(string(b))
	}
	if c.SMTPPass == "" {
		if b, err := os.ReadFile(env("SMTP_PASS_FILE", "/run/secrets/smtp_pass")); err == nil {
			c.SMTPPass = strings.TrimSpace(string(b))
		}
	}
	if c.DemoMode {
		if env("SPACE_QUOTA_MB", "") == "" {
			c.SpaceQuota = 50 << 20
		}
		if env("MAX_FILE_MB", "") == "" {
			c.MaxFile = 50 << 20
		}
	}
	c.Admins = map[string]bool{}
	for _, s := range strings.Split(env("ADMINS", ""), ",") {
		if s = normSlug(s); s != "" {
			c.Admins[s] = true
		}
	}
	c.Quotas = map[string]int64{}
	for _, s := range strings.Split(env("QUOTAS", ""), ",") {
		slug, mb, _ := strings.Cut(s, ":")
		n, err := strconv.ParseInt(strings.TrimSpace(mb), 10, 64)
		if slug = normSlug(slug); slug == "" || err != nil || n <= 0 {
			if strings.TrimSpace(s) != "" {
				log.Printf("HOP_QUOTAS : %q ignoré (attendu espace:Mo)", s)
			}
			continue
		}
		c.Quotas[slug] = n << 20
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return c, fmt.Errorf("HOP_PUBLIC_URL invalide : %q", c.PublicURL)
	}
	c.origin = u.Scheme + "://" + u.Host
	if c.InviteCode != "" && len(c.InviteCode) < 12 {
		return c, fmt.Errorf("HOP_INVITE_CODE trop court (12 caractères minimum)")
	}
	return c, nil
}

func (c Config) quotaFor(slug string) int64 {
	if q, ok := c.Quotas[slug]; ok {
		return q
	}
	return c.SpaceQuota
}

// env lit HOP_<name>, puis FC_<name> (compatibilité) avant de retourner def.
func env(name, def string) string {
	for _, k := range []string{"HOP_" + name, "FC_" + name} {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			return v
		}
	}
	return def
}

func envInt(name string, def int) int {
	v := env(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func envMB(name string, def int64) int64 {
	v := env(name, "")
	if v == "" {
		return def << 20
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		log.Printf("HOP_%s=%q ignoré, valeur par défaut %d Mo", name, v, def)
		return def << 20
	}
	return n << 20
}
