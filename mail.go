package main

// Envoi de liens par mail, via l'API transactionnelle de Brevo (24/10/2026).
//
// Un destinataire = un lien à lui, avec son propre compteur : « usage unique » vaut alors par
// personne, et chaque lien se révoque seul. Le lien est AUTOPORTANT : un mot de passe éventuel
// n'est jamais écrit dans le mail (lien et mot de passe au même endroit ne protègent plus rien),
// l'auteur le transmet par un autre canal.
//
// Réservé aux espaces de FC_ADMINS (cf. mailOnFor), plafonné par envoi et par 24 h : sinon
// n'importe quel espace enverrait des mails depuis le compte Brevo et le domaine de l'administrateur.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var (
	emailRe    = regexp.MustCompile(`^[^@\s<>"',;]+@[^@\s<>"',;]+\.[^@\s<>"',;.]{2,}$`)
	mailClient = &http.Client{Timeout: 15 * time.Second}
)

type mailFail struct {
	Email   string `json:"email"`
	Message string `json:"message"`
}

type mailReport struct {
	Sent   []share    `json:"sent"`
	Failed []mailFail `json:"failed"`
}

// parseEmails accepte des adresses séparées par virgules, points-virgules ou espaces, dans un
// ou plusieurs champs ; les met en minuscules et retire les doublons.
func parseEmails(raw []string) ([]string, string) {
	seen := map[string]bool{}
	out := []string{}
	for _, field := range raw {
		for _, e := range strings.FieldsFunc(field, func(c rune) bool { return c == ',' || c == ';' || unicode.IsSpace(c) }) {
			e = strings.ToLower(e)
			if len(e) > 254 || !emailRe.MatchString(e) {
				return nil, "Adresse invalide : " + e
			}
			if !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	return out, ""
}

// mailCheck valide les destinataires AVANT tout travail (le corps d'un envoi par l'API n'est
// pas encore reçu quand elle est appelée). code 0 = envoi permis.
func (a *App) mailCheck(s *session, raw []string) (emails []string, code int, kind, msg string) {
	if !a.mailOnFor(s.SpaceID, s.Slug) {
		return nil, http.StatusForbidden, "mail_off", "L'envoi par mail n'est pas ouvert à cet espace."
	}
	emails, bad := parseEmails(raw)
	switch {
	case bad != "":
		return nil, http.StatusBadRequest, "bad_email", bad
	case len(emails) == 0:
		return nil, http.StatusBadRequest, "bad_email", "Aucune adresse."
	case len(emails) > maxMailTo:
		return nil, http.StatusBadRequest, "too_many", fmt.Sprintf("%d destinataires au maximum par envoi.", maxMailTo)
	}
	var n int
	a.db.QueryRow(`SELECT COUNT(*) FROM mail_log WHERE space_id = ? AND sent_at > ?`,
		s.SpaceID, time.Now().Add(-24*time.Hour).Unix()).Scan(&n)
	if n+len(emails) > maxMailDay {
		return nil, http.StatusTooManyRequests, "mail_quota",
			fmt.Sprintf("Plafond de %d mails par 24 h : encore %d possible(s).", maxMailDay, max(0, maxMailDay-n))
	}
	return emails, 0, "", ""
}

// mailShares : création de liens + envoi depuis le dialogue de partage (POST …/shares avec emails).
func (a *App) mailShares(w http.ResponseWriter, s *session, itemID string, o shareOpts, raw []string) {
	emails, code, kind, msg := a.mailCheck(s, raw)
	if code != 0 {
		jsonErr(w, code, kind, msg)
		return
	}
	rep := a.sendShares(s, itemID, o, emails)
	if len(rep.Sent) == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "mail_failed",
			"message": "Aucun mail n'est parti : " + rep.Failed[0].Message, "failed": rep.Failed})
		return
	}
	writeJSON(w, http.StatusCreated, rep)
}

// reserveMail réserve une place dans le plafond quotidien : comptage et inscription dans
// mail_log sous le même verrou, pour que deux envois simultanés ne dépassent pas maxMailDay.
// La place est restituée par releaseMail si le mail ne part pas. Commun aux liens simples
// et aux lots : les deux ne doivent jamais diverger sur le plafond.
func (a *App) reserveMail(spaceID string) (int64, error) {
	a.mailMu.Lock()
	defer a.mailMu.Unlock()
	var n int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM mail_log WHERE space_id = ? AND sent_at > ?`,
		spaceID, time.Now().Add(-24*time.Hour).Unix()).Scan(&n); err != nil {
		return 0, err
	}
	if n >= maxMailDay {
		return 0, fmt.Errorf("Plafond de %d mails par 24 h atteint.", maxMailDay)
	}
	res, err := a.db.Exec(`INSERT INTO mail_log (space_id, sent_at) VALUES (?, ?)`, spaceID, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (a *App) releaseMail(logID int64) {
	a.mailMu.Lock()
	defer a.mailMu.Unlock()
	a.db.Exec(`DELETE FROM mail_log WHERE rowid = ?`, logID)
}

// sendShares crée un lien par destinataire et le lui envoie. Un lien dont le mail n'est pas
// parti est retiré : il n'existerait que dans la base, sans personne pour s'en servir.
func (a *App) sendShares(s *session, itemID string, o shareOpts, emails []string) mailReport {
	rep := mailReport{Sent: []share{}, Failed: []mailFail{}}
	var kind, name string
	var size int64
	if err := a.db.QueryRow(`SELECT kind, COALESCE(name, ''), size FROM items WHERE id = ? AND space_id = ?`,
		itemID, s.SpaceID).Scan(&kind, &name, &size); err != nil {
		for _, e := range emails {
			rep.Failed = append(rep.Failed, mailFail{e, "Élément introuvable."})
		}
		return rep
	}
	for _, e := range emails {
		logID, err := a.reserveMail(s.SpaceID)
		if err != nil {
			rep.Failed = append(rep.Failed, mailFail{e, err.Error()})
			continue
		}
		sh, err := a.newShare(s.SpaceID, itemID, o, e)
		if err == nil {
			err = a.sendMail(e, kind, name, size, sh)
			if err != nil {
				a.db.Exec(`DELETE FROM shares WHERE token = ?`, sh.Token)
			}
		}
		if err != nil {
			a.releaseMail(logID)
			rep.Failed = append(rep.Failed, mailFail{e, err.Error()})
			continue
		}
		rep.Sent = append(rep.Sent, sh)
	}
	a.events.publish(s.SpaceID)
	return rep
}

var mailTpl = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="fr"><body style="margin:0;padding:0;background:#f0f0f3">
<div style="max-width:480px;margin:0 auto;padding:40px 28px;background:#ffffff;font-family:-apple-system,'Segoe UI',Helvetica,Arial,sans-serif;color:#0b0b0c">
<p style="margin:0 0 4px;font-size:18px;font-weight:700;word-break:break-word">{{.Title}}</p>
{{if .Size}}<p style="margin:0;color:#58585d;font-size:14px">{{.Size}}</p>{{end}}
{{if .Note}}<p style="margin:14px 0 0;padding:10px 12px;background:#f0f0f3;border-radius:8px;font-size:14px;color:#0b0b0c">{{.Note}}</p>{{end}}
<p style="margin:28px 0"><a href="{{.URL}}" style="display:inline-block;padding:13px 24px;background:#0b0b0c;color:#ffffff;border-radius:10px;text-decoration:none;font-weight:600;font-size:15px">{{.Action}}</a></p>
{{range .Notes}}<p style="margin:0 0 4px;color:#58585d;font-size:13px">{{.}}</p>{{end}}
<p style="margin:32px 0 0;color:#8a8a8f;font-size:12px">{{.From}} · hop</p>
</div></body></html>`))

// sendMail envoie un lien à un destinataire. Ni la clef ni l'adresse ne sont écrites dans les journaux.
func (a *App) sendMail(to, kind, name string, size int64, sh share) error {
	d := struct {
		Title, Size, Note, URL, Action, From string
		Notes                                []string
	}{Title: name, Size: humanSize(size), Note: sh.Note, URL: sh.URL, Action: "Télécharger", From: a.cfg.MailFromName}
	subject := a.cfg.MailFromName + " vous envoie « " + name + " »"
	if kind == "text" {
		d.Title, d.Size, d.Action = "Un texte", "", "Afficher le texte"
		if name != "" {
			d.Title = name
			subject = a.cfg.MailFromName + " vous envoie « " + name + " »"
		} else {
			subject = a.cfg.MailFromName + " vous envoie un texte"
		}
	} else if kind == "batch" {
		d.Action = "Voir les fichiers"
	}
	if sh.ExpiresAt != nil {
		d.Notes = append(d.Notes, "Disponible jusqu'au "+frDate(*sh.ExpiresAt))
	}
	if sh.MaxDownloads != nil {
		d.Notes = append(d.Notes, leftLabel(kind, *sh.MaxDownloads, *sh.MaxDownloads))
	}
	if sh.Protected {
		d.Notes = append(d.Notes, "Mot de passe communiqué séparément")
	}
	var html bytes.Buffer
	if err := mailTpl.Execute(&html, d); err != nil {
		return err
	}
	parts := []string{d.Title}
	if d.Size != "" {
		parts = append(parts, d.Size)
	}
	if d.Note != "" {
		parts = append(parts, "", d.Note)
	}
	parts = append(parts, "", d.Action+" : "+sh.URL, "", strings.Join(d.Notes, "\n"))
	text := strings.Join(parts, "\n")

	return a.deliverMail(to, subject, html.String(), strings.TrimSpace(text))
}

func (a *App) deliverMail(to, subject, htmlContent, textContent string) error {
	if a.cfg.BrevoKey != "" {
		return a.postBrevo(to, subject, htmlContent, textContent)
	}
	if a.cfg.SMTPHost != "" {
		return a.sendSMTP(to, subject, htmlContent, textContent)
	}
	return errors.New("aucun transport mail configuré")
}

func (a *App) sendSMTP(to, subject, htmlContent, textContent string) error {
	addr := net.JoinHostPort(a.cfg.SMTPHost, strconv.Itoa(a.cfg.SMTPPort))
	var auth smtp.Auth
	if a.cfg.SMTPUser != "" {
		auth = smtp.PlainAuth("", a.cfg.SMTPUser, a.cfg.SMTPPass, a.cfg.SMTPHost)
	}
	boundary := "hop-" + newToken(12)
	fromHeader := a.cfg.MailFrom
	if a.cfg.MailFromName != "" {
		fromHeader = mime.BEncoding.Encode("utf-8", a.cfg.MailFromName) + " <" + a.cfg.MailFrom + ">"
	}
	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\n", fromHeader)
	fmt.Fprintf(&msg, "To: %s\r\n", to)
	fmt.Fprintf(&msg, "Subject: %s\r\n", mime.BEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&msg, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&msg, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)
	fmt.Fprintf(&msg, "--%s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n", boundary, textContent)
	fmt.Fprintf(&msg, "--%s\r\nContent-Type: text/html; charset=utf-8\r\n\r\n%s\r\n", boundary, htmlContent)
	fmt.Fprintf(&msg, "--%s--\r\n", boundary)
	if err := smtp.SendMail(addr, auth, a.cfg.MailFrom, []string{to}, msg.Bytes()); err != nil {
		log.Printf("smtp : %v", err)
		return errors.New("service d'envoi SMTP injoignable")
	}
	return nil
}

func (a *App) postBrevo(to, subject, htmlContent, textContent string) error {
	body, _ := json.Marshal(map[string]any{
		"sender":      map[string]string{"name": a.cfg.MailFromName, "email": a.cfg.MailFrom},
		"to":          []map[string]string{{"email": to}},
		"subject":     subject,
		"htmlContent": htmlContent,
		"textContent": textContent,
		"tags":        []string{"hop"},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.brevoURL, bytes.NewReader(body))
	req.Header.Set("api-key", a.cfg.BrevoKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := mailClient.Do(req)
	if err != nil {
		log.Printf("brevo injoignable : %v", err)
		return errors.New("service d'envoi injoignable")
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct{ Code, Message string }
		json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&e)
		log.Printf("brevo %d : %s %s", res.StatusCode, e.Code, e.Message)
		return fmt.Errorf("refusé par le service d'envoi (%d)", res.StatusCode)
	}
	return nil
}

// sendNotifyMail envoie un accusé de réception discret quand un lien public est consulté/téléchargé.
func (a *App) sendNotifyMail(to, title, action string, downloads int64, maxDownloads *int64) {
	if to == "" || a.cfg.DemoMode || a.cfg.MailFrom == "" || (a.cfg.BrevoKey == "" && a.cfg.SMTPHost == "") {
		return
	}
	if title == "" {
		title = "Un texte"
	}
	subject := fmt.Sprintf("hop : « %s » %s", title, action)
	detail := fmt.Sprintf("« %s » vient d'être %s (%s).", title, action, frDate(time.Now().Unix()))
	if maxDownloads != nil {
		detail += fmt.Sprintf("\nCompteur : %d sur %d.", downloads, *maxDownloads)
	}
	html := fmt.Sprintf(`<!doctype html><html lang="fr"><body style="margin:0;padding:24px;background:#f0f0f3;font-family:-apple-system,'Segoe UI',Helvetica,Arial,sans-serif"><div style="max-width:480px;margin:0 auto;padding:28px;background:#fff;color:#0b0b0c"><p style="margin:0 0 8px;font-size:16px;font-weight:700">%s</p><p style="margin:0;color:#58585d;font-size:14px;white-space:pre-line">%s</p></div></body></html>`,
		template.HTMLEscapeString(subject), template.HTMLEscapeString(detail))
	if err := a.deliverMail(to, subject, html, detail); err != nil {
		log.Printf("accusé mail : %v", err)
	}
}
