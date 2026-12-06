package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"reseller-bot/pkg/backend"
	"reseller-bot/pkg/config"
	"reseller-bot/pkg/db"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	qrcode "github.com/skip2/go-qrcode"
)

type Bot struct {
	cfg           *config.Config
	api           *tgbotapi.BotAPI
	client        *backend.Client
	db            *db.DB
	session       *SessionManager
	rateMgr       *RateManager
	siteConfigMgr *SiteConfigManager
	firstSyncDone bool
}

func NewBot(cfg *config.Config, database *db.DB, client *backend.Client) (*Bot, error) {
	httpClient := &http.Client{Timeout: 75 * time.Second}
	api, err := tgbotapi.NewBotAPIWithClient(cfg.BotToken, tgbotapi.APIEndpoint, httpClient)
	if err != nil {
		return nil, err
	}

	b := &Bot{
		cfg:           cfg,
		api:           api,
		client:        client,
		db:            database,
		session:       NewSessionManager(),
		rateMgr:       NewRateManager(),
		siteConfigMgr: NewSiteConfigManager(),
	}

	b.loadPersistedAdminIDs()
	return b, nil
}

func (b *Bot) Start(ctx context.Context) {
	log.Printf("Authorized on account %s", b.api.Self.UserName)

	// Sync admin IDs and bot config from server on startup
	b.syncAdminIDsFromServer(ctx)
	b.syncBotConfigFromServer(ctx)
	b.syncBotUsersFromServer(ctx)

	go b.siteConfigMgr.GetSiteConfig(ctx, b.client)
	go b.startPoller(ctx)

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := b.api.GetUpdatesChan(u)

	for {
		select {
		case <-ctx.Done():
			log.Println("Stopping bot...")
			return
		case update := <-updates:
			go b.handleUpdate(update)
		}
	}
}

func (b *Bot) startPoller(ctx context.Context) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	lastExpiryCheck := time.Time{}
	lastAdminSync := time.Now() // Already synced on startup

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.syncRechargeStatus(ctx)
			b.syncBotConfigFromServer(ctx)

			// Sync admin IDs from server every 5 minutes
			if time.Since(lastAdminSync) >= 5*time.Minute {
				b.syncAdminIDsFromServer(ctx)
				lastAdminSync = time.Now()
			}

			if time.Since(lastExpiryCheck) >= 24*time.Hour {
				b.checkExpiryReminders(ctx)
				lastExpiryCheck = time.Now()
			}
		}
	}
}

func (b *Bot) syncRechargeStatus(ctx context.Context) {
	resp, err := b.client.GetRechargeList(ctx, "customer_topup", "", 1, 100)
	if err != nil || resp == nil {
		return
	}

	isFirstSync := !b.firstSyncDone

	for _, order := range resp.List {
		if order.Status == "approved" || order.Status == "rejected" {
			notified, err := b.db.IsRechargeNotified(order.ID, order.Status)
			if err != nil || notified {
				continue
			}

			// On initial startup sync, seed past historical orders into DB silently without sending telegram message spam
			if isFirstSync {
				_ = b.db.SaveRechargeNotified(order.ID, order.Status)
				continue
			}

			user, err := b.db.GetUserByBackendID(order.CustomerUserID)
			if err != nil || user == nil {
				continue
			}

			userObj := &tgbotapi.User{ID: user.TelegramID}
			var msgText string
			if order.Status == "approved" {
				msgText = Tr(getLang(userObj), "balance_credited", FormatMoney(order.OriginalAmount))
			} else {
				reason := order.RejectReason
				if reason == "" {
					reason = "-"
				}
				msgText = Tr(getLang(userObj), "recharge_rejected_user", FormatMoney(order.OriginalAmount), reason)
			}

			b.sendSimpleMessage(user.TelegramID, msgText)
			_ = b.db.SaveRechargeNotified(order.ID, order.Status)
		}
	}

	b.firstSyncDone = true
}

func (b *Bot) getSubscriptionConfigs(ctx context.Context, subID int64) []string {
	nodes, err := b.client.GetDownloadNodes(ctx, subID)
	if err != nil || len(nodes) == 0 {
		return nil
	}
	var configs []string
	for _, node := range nodes {
		prof, err := b.client.GetUserSubscribeProfile(ctx, subID, node.NodeID, "")
		if err == nil && prof != nil && len(prof.Content) > 0 {
			cfgStr := strings.TrimSpace(string(prof.Content))
			if cfgStr != "" {
				configs = append(configs, cfgStr)
			}
		}
	}
	return configs
}

func (b *Bot) checkExpiryReminders(ctx context.Context) {
	remEnabled, _ := b.db.GetSetting("reminders_enabled")
	if remEnabled == "off" {
		return
	}

	// Prefer batched expiring subscription endpoint (avoids N+1 per-user requests)
	page := 1
	const pageSize = 100
	for {
		resp, err := b.client.GetAllUserSubscriptions(ctx, page, pageSize, "", 72)
		if err != nil {
			// Fallback to legacy per-user polling only if backend endpoint is unavailable
			b.checkExpiryRemindersLegacy(ctx)
			return
		}
		if resp == nil || len(resp.List) == 0 {
			break
		}

		for _, item := range resp.List {
			if item.ExpireTime <= 0 {
				continue
			}
			rem := time.Until(time.Unix(item.ExpireTime/1000, 0))
			if rem <= 0 {
				continue
			}

			var tgID int64 = item.TelegramID
			if tgID <= 0 {
				if u, uErr := b.db.GetUserByBackendID(item.UserID); uErr == nil && u != nil {
					tgID = u.TelegramID
				}
			}
			if tgID <= 0 {
				continue
			}

			subName := item.CustomName
			if subName == "" {
				subName = item.PlanName
			}
			userObj := &tgbotapi.User{ID: tgID}

			if rem <= 24*time.Hour {
				sent, err := b.db.IsReminderSent(item.ID, "1day")
				if err == nil && !sent {
					msgText := Tr(getLang(userObj), "expiry_reminder_1day", escapeMarkdown(subName))
					b.sendSimpleMessage(tgID, msgText)
					_ = b.db.SaveReminderSent(item.ID, "1day")
				}
			} else if rem <= 72*time.Hour {
				sent, err := b.db.IsReminderSent(item.ID, "3days")
				if err == nil && !sent {
					msgText := Tr(getLang(userObj), "expiry_reminder_3days", escapeMarkdown(subName))
					b.sendSimpleMessage(tgID, msgText)
					_ = b.db.SaveReminderSent(item.ID, "3days")
				}
			}
		}

		if int64(page*pageSize) >= resp.Total {
			break
		}
		page++
	}
}

func (b *Bot) checkExpiryRemindersLegacy(ctx context.Context) {
	users, err := b.db.GetAllUsers()
	if err != nil || len(users) == 0 {
		return
	}

	for _, u := range users {
		subs, err := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 100)
		if err != nil || subs == nil || len(subs.List) == 0 {
			continue
		}

		userObj := &tgbotapi.User{ID: u.TelegramID}
		for _, sub := range subs.List {
			if !b.isSubscriptionEligibleForReminder(&sub) {
				continue
			}

			rem := time.Until(time.Unix(sub.ExpireTime/1000, 0))
			if rem > 0 && rem <= 24*time.Hour {
				sent, err := b.db.IsReminderSent(sub.ID, "1day")
				if err == nil && !sent {
					msgText := Tr(getLang(userObj), "expiry_reminder_1day", escapeMarkdown(sub.GetName()))
					b.sendSimpleMessage(u.TelegramID, msgText)
					_ = b.db.SaveReminderSent(sub.ID, "1day")
				}
			} else if rem > 0 && rem <= 72*time.Hour {
				sent, err := b.db.IsReminderSent(sub.ID, "3days")
				if err == nil && !sent {
					msgText := Tr(getLang(userObj), "expiry_reminder_3days", escapeMarkdown(sub.GetName()))
					b.sendSimpleMessage(u.TelegramID, msgText)
					_ = b.db.SaveReminderSent(sub.ID, "3days")
				}
			}
		}
	}
}

func (b *Bot) isSubscriptionEligibleForReminder(sub *backend.SubscriptionItem) bool {
	if sub.ExpireTime <= 0 {
		return false
	}

	// Bot ownership verification:
	// If this bot instance has a specific BotID configured (> 0):
	// 1. If the subscription plan has BotID set (> 0), it MUST match this bot.
	// 2. A reseller bot must never notify for a direct main platform subscription (ResellerSubscriptionID == 0).
	if b.cfg != nil && b.cfg.BotID > 0 {
		if sub.Subscribe.BotID > 0 && sub.Subscribe.BotID != b.cfg.BotID {
			return false
		}
		if sub.ResellerSubscriptionID == 0 && sub.Subscribe.ResellerSubscriptionID == 0 {
			return false
		}
	} else if b.cfg != nil && b.cfg.BotID == 0 {
		// If this bot instance is configured as the main bot (BotID == 0):
		// It must only notify for main platform direct subscriptions (not reseller subscriptions).
		if sub.ResellerSubscriptionID > 0 || sub.Subscribe.ResellerSubscriptionID > 0 || sub.Subscribe.BotID > 0 {
			return false
		}
	}
	return true
}

type ProtocolSupport struct {
	HasOpenVPN     bool
	HasWireGuard   bool
	HasIKEv2       bool
	HasL2TP        bool
	HasSSH         bool
	OpenVPNNodes   []backend.DownloadNode
	WireGuardNodes []backend.DownloadNode
	IKEv2Nodes     []backend.DownloadNode
	L2TPNodes      []backend.DownloadNode
	SSHNodes       []backend.DownloadNode
}

func analyzeDownloadNodes(nodes []backend.DownloadNode) ProtocolSupport {
	var ps ProtocolSupport
	for _, n := range nodes {
		proto := strings.ToLower(strings.TrimSpace(n.Protocol))
		var isOvpn, isWg, isIkev2, isL2tp, isSsh bool

		if strings.Contains(proto, "openvpn") || proto == "ovpn" || proto == "ov" {
			isOvpn = true
		}
		if strings.Contains(proto, "wireguard") || strings.Contains(proto, "amnezia") || proto == "awg" || proto == "wg" {
			isWg = true
		}
		if strings.Contains(proto, "ikev2") || proto == "ipsec" {
			isIkev2 = true
		}
		if strings.Contains(proto, "l2tp") {
			isL2tp = true
		}
		if proto == "ssh" || strings.HasPrefix(proto, "ssh-") {
			isSsh = true
		}

		for _, f := range n.Formats {
			fl := strings.ToLower(strings.TrimSpace(f))
			if strings.Contains(fl, "openvpn") || fl == "ovpn" || fl == "ov" {
				isOvpn = true
			}
			if strings.Contains(fl, "wireguard") || strings.Contains(fl, "amnezia") || fl == "awg" || fl == "wg" || fl == "conf" {
				isWg = true
			}
			if strings.Contains(fl, "ikev2") || fl == "sswan" || fl == "ps1" {
				isIkev2 = true
			}
			if strings.Contains(fl, "l2tp") {
				isL2tp = true
			}
			if fl == "ssh" || fl == "ssh-txt" {
				isSsh = true
			}
		}

		if isOvpn {
			ps.HasOpenVPN = true
			ps.OpenVPNNodes = append(ps.OpenVPNNodes, n)
		}
		if isWg {
			ps.HasWireGuard = true
			ps.WireGuardNodes = append(ps.WireGuardNodes, n)
		}
		if isIkev2 {
			ps.HasIKEv2 = true
			ps.IKEv2Nodes = append(ps.IKEv2Nodes, n)
		}
		if isL2tp {
			ps.HasL2TP = true
			ps.L2TPNodes = append(ps.L2TPNodes, n)
		}
		if isSsh {
			ps.HasSSH = true
			ps.SSHNodes = append(ps.SSHNodes, n)
		}
	}
	return ps
}

func parseFirstDomain(domainStr string) string {
	domainStr = strings.TrimSpace(domainStr)
	if domainStr == "" {
		return ""
	}
	fields := strings.FieldsFunc(domainStr, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(fields) > 0 {
		d := strings.TrimSpace(fields[0])
		d = strings.TrimPrefix(d, "https://")
		d = strings.TrimPrefix(d, "http://")
		if idx := strings.Index(d, "/"); idx != -1 {
			d = d[:idx]
		}
		return strings.TrimSpace(d)
	}
	return ""
}

func (b *Bot) resolveSubscribeDomainAndPath() (domain string, path string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Check local bot setting from SQLite (custom_sub_domain) or synced effective_subscribe_domain
	if b.db != nil {
		if customDom, _ := b.db.GetSetting("custom_sub_domain"); strings.TrimSpace(customDom) != "" {
			domain = parseFirstDomain(customDom)
		}
		if domain == "" {
			if cachedDom, _ := b.db.GetSetting("effective_subscribe_domain"); strings.TrimSpace(cachedDom) != "" {
				domain = parseFirstDomain(cachedDom)
			}
		}
		if cachedPath, _ := b.db.GetSetting("subscribe_path"); strings.TrimSpace(cachedPath) != "" {
			path = strings.TrimSpace(cachedPath)
		}
	}

	// 2. Fetch reseller custom / effective domain from backend if not cached yet
	if domain == "" && b.client != nil {
		resellerSubDom, err := b.client.GetResellerSubscribeDomain(ctx)
		if err == nil && resellerSubDom != nil && resellerSubDom.EffectiveDomain != "" {
			domain = parseFirstDomain(resellerSubDom.EffectiveDomain)
			if b.db != nil && domain != "" {
				_ = b.db.SetSetting("effective_subscribe_domain", domain)
			}
		}
	}

	// 3. Fetch site config for subscribe_path and fallback domain
	if b.siteConfigMgr != nil {
		siteCfg := b.siteConfigMgr.GetSiteConfig(ctx, b.client)
		if siteCfg != nil {
			if path == "" {
				path = strings.TrimSpace(siteCfg.Subscribe.SubscribePath)
			}
			if domain == "" {
				domain = parseFirstDomain(siteCfg.Subscribe.ResellerDomain)
			}
			if domain == "" {
				domain = parseFirstDomain(siteCfg.Subscribe.SubscribeDomain)
			}
			if domain == "" {
				domain = parseFirstDomain(siteCfg.Site.Host)
			}
		}
	}

	// 4. Fallback to client base URL / BackendURL host
	if domain == "" && b.client != nil {
		domain = parseFirstDomain(b.client.GetBaseURL())
	}
	if domain == "" && b.cfg != nil {
		domain = parseFirstDomain(b.cfg.BackendURL)
	}
	if domain == "" {
		domain = "panel.archnets.com"
	}

	if path == "" {
		path = "/v1/subscribe/config"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return domain, path
}

func (b *Bot) getSubscribeLink(token string) string {
	domain, path := b.resolveSubscribeDomainAndPath()
	return fmt.Sprintf("https://%s%s?token=%s", domain, path, url.QueryEscape(token))
}

func (b *Bot) getSubStatusPageURL(token string) string {
	if strings.TrimSpace(token) == "" {
		return ""
	}
	domain, _ := b.resolveSubscribeDomainAndPath()
	return fmt.Sprintf("https://%s/sub/%s", domain, url.PathEscape(token))
}

func (b *Bot) getMaxTopupIRT() int64 {
	if b.db != nil {
		if val, _ := b.db.GetSetting("max_topup_irt"); strings.TrimSpace(val) != "" {
			if parsed, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64); err == nil && parsed > 0 {
				return parsed
			}
		}
	}
	return 25000000
}

func (b *Bot) sendSubscriptionMessage(chatID int64, text string, subLink string, replyMarkup *TelegramInlineKeyboardMarkup) {
	qrEnabled := "on"
	if b.db != nil {
		if val, _ := b.db.GetSetting("qr_enabled"); val != "" {
			qrEnabled = val
		}
	}

	hasKeyboard := replyMarkup != nil && len(replyMarkup.InlineKeyboard) > 0

	if qrEnabled == "on" && strings.TrimSpace(subLink) != "" {
		pngBytes, err := qrcode.Encode(subLink, qrcode.Medium, 256)
		if err != nil {
			log.Printf("sendSubscriptionMessage QR encode failed for %d: %v", chatID, err)
		} else if len(pngBytes) > 0 {
			photoUpload := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{
				Name:  "qrcode.png",
				Bytes: pngBytes,
			})
			photoUpload.Caption = text
			photoUpload.ParseMode = tgbotapi.ModeMarkdown
			if hasKeyboard {
				photoUpload.ReplyMarkup = *replyMarkup
			}
			if _, sendErr := b.api.Send(photoUpload); sendErr == nil {
				return
			} else {
				log.Printf("sendSubscriptionMessage photo markdown failed for %d (%v), retrying plain text", chatID, sendErr)
				photoUpload.ParseMode = ""
				if _, retryErr := b.api.Send(photoUpload); retryErr == nil {
					return
				} else {
					log.Printf("sendSubscriptionMessage photo plain text fallback failed for %d: %v", chatID, retryErr)
				}
			}
		}
	}

	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = tgbotapi.ModeMarkdown
	if hasKeyboard {
		msg.ReplyMarkup = *replyMarkup
	}
	if _, err := b.api.Send(msg); err != nil {
		log.Printf("sendSubscriptionMessage text markdown failed for %d (%v), retrying plain text", chatID, err)
		msg.ParseMode = ""
		if _, retryErr := b.api.Send(msg); retryErr != nil {
			log.Printf("sendSubscriptionMessage text message fallback failed for %d: %v", chatID, retryErr)
		}
	}
}

func (b *Bot) handleUpdate(update tgbotapi.Update) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Recovered from panic in update handler: %v", r)
		}
	}()

	if update.Message != nil {
		b.handleMessage(update.Message)
	} else if update.CallbackQuery != nil {
		b.handleCallbackQuery(update.CallbackQuery)
	}
}

func (b *Bot) isOwner(chatID int64) bool {
	return b.isAdmin(chatID)
}
func (b *Bot) addAdminIDInMemory(chatID int64) {
	for _, id := range b.cfg.AdminChatIDs {
		if id == chatID {
			return
		}
	}
	b.cfg.AdminChatIDs = append(b.cfg.AdminChatIDs, chatID)
}

func (b *Bot) loadPersistedAdminIDs() {
	val, err := b.db.GetSetting("admin_chat_ids")
	if err != nil || strings.TrimSpace(val) == "" {
		return
	}
	parts := strings.Split(val, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		id, err := strconv.ParseInt(p, 10, 64)
		if err == nil && id > 0 {
			b.addAdminIDInMemory(id)
		}
	}
}

func (b *Bot) addAdminChatID(chatID int64) {
	b.addAdminIDInMemory(chatID)
	b.persistAdminIDs()
}

func (b *Bot) persistAdminIDs() {
	var ids []string
	for _, id := range b.cfg.AdminChatIDs {
		ids = append(ids, fmt.Sprintf("%d", id))
	}
	_ = b.db.SetSetting("admin_chat_ids", strings.Join(ids, ","))
}

func (b *Bot) syncAdminIDsFromServer(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	resp, err := b.client.GetBotAdminIDs(ctx)
	if err != nil {
		log.Printf("[syncAdminIDs] Failed to fetch admin IDs from server: %v", err)
		return
	}

	serverIDs := strings.TrimSpace(resp.AdminChatIDs)
	if serverIDs == "" {
		// Server has no admin IDs set — keep local state as-is
		return
	}

	// Parse server-side admin IDs
	var newIDs []int64
	parts := strings.Split(serverIDs, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		id, err := strconv.ParseInt(p, 10, 64)
		if err == nil && id > 0 {
			newIDs = append(newIDs, id)
		}
	}

	if len(newIDs) == 0 {
		return
	}

	// Replace in-memory admin IDs with server-authoritative list
	// Server is the source of truth — the owner is always IDs[0]
	b.cfg.AdminChatIDs = newIDs
	b.persistAdminIDs()
	log.Printf("[syncAdminIDs] Synced %d admin IDs from server", len(newIDs))
}

func (b *Bot) syncBotConfigFromServer(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cfg, err := b.client.GetBotConfig(ctx)
	if err != nil {
		log.Printf("[syncBotConfig] Failed to fetch bot config from server: %v", err)
		return
	}
	if cfg == nil {
		return
	}

	// 1. Text and media settings (sync clears too so resets from web panel propagate)
	_ = b.db.SetSetting("welcome_text", cfg.WelcomeText)
	_ = b.db.SetSetting("welcome_image", cfg.WelcomeImage)
	_ = b.db.SetSetting("support_text", cfg.SupportText)
	_ = b.db.SetSetting("support_image", cfg.SupportImage)
	_ = b.db.SetSetting("required_channel", cfg.RequiredChannel)
	if cfg.QREnabled {
		_ = b.db.SetSetting("qr_enabled", "on")
	} else {
		_ = b.db.SetSetting("qr_enabled", "off")
	}
	if cfg.RemindersEnabled {
		_ = b.db.SetSetting("reminders_enabled", "on")
	} else {
		_ = b.db.SetSetting("reminders_enabled", "off")
	}

	// 1b. Sync effective subscribe domain, path, and top-up limit
	if cfg.EffectiveSubscribeDomain != "" {
		_ = b.db.SetSetting("effective_subscribe_domain", cfg.EffectiveSubscribeDomain)
	}
	if cfg.SubscribePath != "" {
		_ = b.db.SetSetting("subscribe_path", cfg.SubscribePath)
	}
	if cfg.MaxTopupIrt > 0 {
		_ = b.db.SetSetting("max_topup_irt", strconv.FormatInt(cfg.MaxTopupIrt, 10))
	}

	// 1c. Sync custom menu layout, menu options & trial settings
	if len(cfg.MenuLayout) > 0 {
		if raw, mErr := json.Marshal(cfg.MenuLayout); mErr == nil {
			_ = b.db.SetSetting("menu_layout", string(raw))
		}
	} else {
		_ = b.db.SetSetting("menu_layout", "")
	}
	if cfg.MenuOptions != nil {
		if raw, oErr := json.Marshal(cfg.MenuOptions); oErr == nil {
			_ = b.db.SetSetting("menu_options", string(raw))
		}
	} else {
		_ = b.db.SetSetting("menu_options", "")
	}
	if cfg.MessageTemplates != nil {
		if raw, tErr := json.Marshal(cfg.MessageTemplates); tErr == nil {
			_ = b.db.SetSetting("message_templates", string(raw))
		}
	} else {
		_ = b.db.SetSetting("message_templates", "")
	}
	if cfg.TrialEnabled {
		_ = b.db.SetSetting("trial_enabled", "on")
	} else {
		_ = b.db.SetSetting("trial_enabled", "off")
	}
	if cfg.TrialTrafficBytes > 0 {
		_ = b.db.SetSetting("trial_traffic_bytes", strconv.FormatInt(cfg.TrialTrafficBytes, 10))
	}
	if cfg.TrialHours > 0 {
		_ = b.db.SetSetting("trial_hours", strconv.FormatInt(cfg.TrialHours, 10))
	}
	if cfg.TrialRequirePhone {
		_ = b.db.SetSetting("trial_require_phone", "on")
	} else {
		_ = b.db.SetSetting("trial_require_phone", "off")
	}

	// 2. Tag mappings (full replacement so removals in panel propagate)
	if cfg.TagMappings != nil {
		_ = b.db.ReplaceTagMappings(cfg.TagMappings)
	}

	// 3. Staff list (full replacement so removals in panel propagate)
	if cfg.StaffList != nil {
		staffRows := make([]db.Staff, 0, len(cfg.StaffList))
		for _, s := range cfg.StaffList {
			staffRows = append(staffRows, db.Staff{
				TelegramID:  s.TelegramID,
				DisplayName: s.DisplayName,
				AddedAt:     s.AddedAt,
			})
		}
		_ = b.db.ReplaceStaff(staffRows)
	}

	log.Printf("[syncBotConfig] Successfully synced bot config from server (channel: %s, staff: %d, tags: %d)",
		cfg.RequiredChannel, len(cfg.StaffList), len(cfg.TagMappings))
}

func (b *Bot) syncBotUsersFromServer(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	users, err := b.client.GetBotUsers(ctx)
	if err != nil {
		log.Printf("[syncBotUsers] Failed to fetch bot users from server: %v", err)
		return
	}

	synced := 0
	for _, u := range users {
		if u.TelegramID <= 0 || u.UserID <= 0 {
			continue
		}
		err := b.db.SaveUser(&db.User{
			TelegramID: u.TelegramID,
			UserID:     u.UserID,
			CreatedAt:  u.CreatedAt,
		})
		if err == nil {
			synced++
		}
	}

	log.Printf("[syncBotUsers] Successfully rehydrated %d users from backend", synced)
}

func (b *Bot) pushBotConfigToBackend(update *backend.BotConfigUpdate) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := b.client.UpdateBotConfig(ctx, update)
		if err != nil {
			log.Printf("[pushBotConfigToBackend] Failed to push update to backend: %v", err)
		}
	}()
}

func (b *Bot) syncStaffToBackend() {
	staffList, err := b.db.GetStaffList()
	if err != nil {
		return
	}
	items := make([]backend.BotStaffItem, 0, len(staffList))
	for _, s := range staffList {
		items = append(items, backend.BotStaffItem{
			TelegramID:  s.TelegramID,
			DisplayName: s.DisplayName,
			AddedAt:     s.AddedAt,
		})
	}
	b.pushBotConfigToBackend(&backend.BotConfigUpdate{StaffList: items})
}

func (b *Bot) isAdmin(chatID int64) bool {
	for _, id := range b.cfg.AdminChatIDs {
		if chatID == id {
			return true
		}
	}
	isStaff, err := b.db.IsStaff(chatID)
	if err == nil && isStaff {
		return true
	}
	return false
}

func (b *Bot) getAllAdminIDs() []int64 {
	adminMap := make(map[int64]bool)
	for _, id := range b.cfg.AdminChatIDs {
		adminMap[id] = true
	}
	staff, err := b.db.GetStaffList()
	if err == nil {
		for _, s := range staff {
			adminMap[s.TelegramID] = true
		}
	}
	var result []int64
	for id := range adminMap {
		result = append(result, id)
	}
	return result
}

func FormatProgressBar(used int64, total int64) string {
	if total <= 0 {
		return "[░░░░░░░░░░] 0%"
	}
	pct := (float64(used) / float64(total)) * 100.0
	if pct > 100.0 {
		pct = 100.0
	}
	if pct < 0.0 {
		pct = 0.0
	}
	filled := int(math.Round(pct / 10.0))
	if filled > 10 {
		filled = 10
	}
	if filled < 0 {
		filled = 0
	}
	bar := strings.Repeat("▓", filled) + strings.Repeat("░", 10-filled)
	return fmt.Sprintf("[%s] %.0f%%", bar, pct)
}

func BuildSubscriptionDetailText(database *db.DB, item *backend.SubscriptionItem, subLink string, lang string) string {
	usedTraffic := item.Upload + item.Download
	remTraffic := item.Traffic - usedTraffic
	if remTraffic < 0 {
		remTraffic = 0
	}
	remTrafficStr := Tr(lang, "remaining_traffic", FormatTraffic(remTraffic))
	titleWithRem := fmt.Sprintf("%s (%s)", item.GetName(), remTrafficStr)

	planType := strings.TrimSpace(item.Subscribe.Name)
	if planType == "" {
		planType = "—"
	}

	categoryLine := ""
	if len(item.Subscribe.NodeTags) > 0 {
		var resolved []string
		for _, t := range item.Subscribe.NodeTags {
			tag := strings.TrimSpace(t)
			if tag == "" {
				continue
			}
			if database != nil {
				disp, err := database.GetTagMapping(tag)
				if err == nil && disp != "" {
					resolved = append(resolved, disp)
					continue
				}
			}
			resolved = append(resolved, tag)
		}
		if len(resolved) > 0 {
			categoryLine = fmt.Sprintf("- دسته: %s\n", escapeMarkdown(strings.Join(resolved, "، ")))
		}
	}

	var devicesStr string
	if item.Subscribe.DeviceLimit > 0 {
		devicesStr = fmt.Sprintf("%d از %d متصل", item.OnlineCount, item.Subscribe.DeviceLimit)
	} else {
		devicesStr = fmt.Sprintf("%d متصل (بدون محدودیت)", item.OnlineCount)
	}

	startDateStr := "—"
	if item.StartTime > 0 {
		startDateStr = time.Unix(item.StartTime/1000, 0).Format("2006-01-02")
	}

	totalTrafficStr := FormatTraffic(item.Traffic)
	usedTrafficStr := FormatTraffic(usedTraffic)
	progressBarStr := FormatProgressBar(usedTraffic, item.Traffic)

	expStr := "بدون انقضا"
	if item.ExpireTime > 0 {
		expDateStr := time.Unix(item.ExpireTime/1000, 0).Format("2006-01-02")
		nowMs := time.Now().UnixMilli()
		daysRem := int(math.Ceil(float64(item.ExpireTime-nowMs) / float64(86400*1000)))
		if daysRem > 0 {
			expStr = fmt.Sprintf("%s (%d روز مانده)", expDateStr, daysRem)
		} else {
			expStr = fmt.Sprintf("%s (منقضی شده)", expDateStr)
		}
	}

	return fmt.Sprintf(MsgSubDetail,
		escapeMarkdown(titleWithRem),
		escapeMarkdown(planType),
		categoryLine,
		escapeMarkdown(devicesStr),
		escapeMarkdown(startDateStr),
		escapeMarkdown(totalTrafficStr),
		escapeMarkdown(usedTrafficStr),
		escapeMarkdown(progressBarStr),
		escapeMarkdown(expStr),
		subLink,
	)
}

func BuildSubscriptionDetailTextWithBot(bot *Bot, item *backend.SubscriptionItem, subLink string, lang string) string {
	if bot != nil {
		if custom := bot.getMessageTemplate("sub_detail"); custom != "" {
			usedTraffic := item.Upload + item.Download
			remTraffic := item.Traffic - usedTraffic
			if remTraffic < 0 {
				remTraffic = 0
			}
			planType := strings.TrimSpace(item.Subscribe.Name)
			if planType == "" {
				planType = "—"
			}
			var devicesStr string
			if item.Subscribe.DeviceLimit > 0 {
				devicesStr = fmt.Sprintf("%d از %d متصل", item.OnlineCount, item.Subscribe.DeviceLimit)
			} else {
				devicesStr = fmt.Sprintf("%d متصل (بدون محدودیت)", item.OnlineCount)
			}
			startDateStr := "—"
			if item.StartTime > 0 {
				startDateStr = time.Unix(item.StartTime/1000, 0).Format("2006-01-02")
			}
			expStr := "بدون انقضا"
			if item.ExpireTime > 0 {
				expDateStr := time.Unix(item.ExpireTime/1000, 0).Format("2006-01-02")
				nowMs := time.Now().UnixMilli()
				daysRem := int(math.Ceil(float64(item.ExpireTime-nowMs) / float64(86400*1000)))
				if daysRem > 0 {
					expStr = fmt.Sprintf("%s (%d روز مانده)", expDateStr, daysRem)
				} else {
					expStr = fmt.Sprintf("%s (منقضی شده)", expDateStr)
				}
			}
			return renderMessageTemplate(custom, map[string]string{
				"name":        escapeMarkdown(item.GetName()),
				"plan":        escapeMarkdown(planType),
				"devices":     escapeMarkdown(devicesStr),
				"start_date":  escapeMarkdown(startDateStr),
				"total":       escapeMarkdown(FormatTraffic(item.Traffic)),
				"used":        escapeMarkdown(FormatTraffic(usedTraffic)),
				"remaining":   escapeMarkdown(FormatTraffic(remTraffic)),
				"progress":    escapeMarkdown(FormatProgressBar(usedTraffic, item.Traffic)),
				"expire_date": escapeMarkdown(expStr),
				"sub_link":    subLink,
			})
		}
	}
	return BuildSubscriptionDetailText(func() *db.DB {
		if bot != nil {
			return bot.db
		}
		return nil
	}(), item, subLink, lang)
}

func (b *Bot) getMessageTemplate(key string) string {
	if b.db == nil {
		return ""
	}
	raw, _ := b.db.GetSetting("message_templates")
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var tmpls map[string]string
	if err := json.Unmarshal([]byte(raw), &tmpls); err != nil {
		return ""
	}
	return strings.TrimSpace(tmpls[key])
}

func (b *Bot) renderSectionMessage(key string, fallback string, vars map[string]string) string {
	tmpl := b.getMessageTemplate(key)
	if tmpl == "" {
		return fallback
	}
	return renderMessageTemplate(tmpl, vars)
}

func renderMessageTemplate(tmpl string, vars map[string]string) string {
	out := tmpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

func (b *Bot) isTrialEnabled() bool {
	if b.db == nil {
		return false
	}
	val, _ := b.db.GetSetting("trial_enabled")
	return val == "on"
}

func (b *Bot) isTrialPhoneRequired() bool {
	if b.db == nil {
		return false
	}
	val, _ := b.db.GetSetting("trial_require_phone")
	return val == "on"
}

func (b *Bot) getMenuLayout() [][]backend.BotMenuButton {
	if b.db == nil {
		return nil
	}
	raw, _ := b.db.GetSetting("menu_layout")
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var layout [][]backend.BotMenuButton
	if err := json.Unmarshal([]byte(raw), &layout); err != nil {
		return nil
	}
	return layout
}

func (b *Bot) getMenuOptions() *backend.BotMenuOptions {
	if b.db == nil {
		return nil
	}
	raw, _ := b.db.GetSetting("menu_options")
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var opts backend.BotMenuOptions
	if err := json.Unmarshal([]byte(raw), &opts); err != nil {
		return nil
	}
	return &opts
}

func (b *Bot) getMenuMode() string {
	opts := b.getMenuOptions()
	if opts == nil {
		return "reply"
	}
	switch strings.ToLower(strings.TrimSpace(opts.MenuMode)) {
	case "inline_glass":
		return "inline_glass"
	case "both":
		return "both"
	default:
		return "reply"
	}
}

func (b *Bot) getMainMenuKeyboard(isAdmin bool) TelegramReplyKeyboardMarkup {
	return MainMenuKeyboardFromLayout(isAdmin, b.getMenuLayout(), b.isTrialEnabled(), b.getMenuOptions())
}

func (b *Bot) getMainMenuInlineKeyboard(isAdmin bool) TelegramInlineKeyboardMarkup {
	return MainMenuInlineKeyboardFromLayout(isAdmin, b.getMenuLayout(), b.isTrialEnabled())
}

func (b *Bot) getEffectiveLayoutForActions() [][]backend.BotMenuButton {
	layout := b.getMenuLayout()
	if len(layout) > 0 {
		return layout
	}
	defaultLayout := [][]backend.BotMenuButton{
		{
			{Action: "buy_service", Label: BtnBuyService, Enabled: true},
			{Action: "my_subscriptions", Label: BtnMySubscriptions, Enabled: true},
		},
		{
			{Action: "account_info", Label: BtnAccountInfo, Enabled: true},
			{Action: "top_up_balance", Label: BtnTopUpBalance, Enabled: true},
		},
	}
	if b.isTrialEnabled() {
		defaultLayout = append(defaultLayout, []backend.BotMenuButton{
			{Action: "claim_trial", Label: BtnClaimTrial, Enabled: true},
			{Action: "contact_support", Label: BtnContactSupport, Enabled: true},
		})
	} else {
		defaultLayout = append(defaultLayout, []backend.BotMenuButton{
			{Action: "contact_support", Label: BtnContactSupport, Enabled: true},
		})
	}
	return defaultLayout
}

func (b *Bot) getEffectiveMainReplyMarkup(isAdmin bool) interface{} {
	if b.getMenuMode() == "inline_glass" {
		return tgbotapi.NewRemoveKeyboard(true)
	}
	return b.getMainMenuKeyboard(isAdmin)
}

func (b *Bot) clearReplyKeyboardIfGlass(chatID int64) {
	if b.api == nil || b.getMenuMode() != "inline_glass" {
		return
	}
	rmMsg := tgbotapi.NewMessage(chatID, "✨")
	rmMsg.ReplyMarkup = tgbotapi.NewRemoveKeyboard(true)
	if sent, err := b.api.Send(rmMsg); err == nil && sent.MessageID > 0 {
		_, _ = b.api.Request(tgbotapi.NewDeleteMessage(chatID, sent.MessageID))
	}
}

func (b *Bot) sendWelcomeMenu(chatID int64, isAdmin bool, welcomeText string, welcomeImage string) {
	mode := b.getMenuMode()
	switch mode {
	case "inline_glass":
		// Explicitly clear any previously cached Telegram ReplyKeyboardMarkup before showing glass inline menu
		b.clearReplyKeyboardIfGlass(chatID)
		if welcomeImage != "" {
			reply := tgbotapi.NewPhoto(chatID, tgbotapi.FileID(welcomeImage))
			reply.Caption = welcomeText
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getMainMenuInlineKeyboard(isAdmin)
			b.sendPhotoWithMarkdownFallback(chatID, reply)
		} else {
			reply := tgbotapi.NewMessage(chatID, welcomeText)
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getMainMenuInlineKeyboard(isAdmin)
			b.sendChattableWithMarkdownFallback(chatID, reply)
		}
	case "both":
		// Send reply keyboard on welcome and follow with glass inline buttons
		if welcomeImage != "" {
			reply := tgbotapi.NewPhoto(chatID, tgbotapi.FileID(welcomeImage))
			reply.Caption = welcomeText
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
			b.sendPhotoWithMarkdownFallback(chatID, reply)
		} else {
			reply := tgbotapi.NewMessage(chatID, welcomeText)
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
			b.sendChattableWithMarkdownFallback(chatID, reply)
		}
		glassMsg := tgbotapi.NewMessage(chatID, "📱 *منوی سریع شیشه‌ای:*")
		glassMsg.ParseMode = tgbotapi.ModeMarkdown
		glassMsg.ReplyMarkup = b.getMainMenuInlineKeyboard(isAdmin)
		b.sendChattableWithMarkdownFallback(chatID, glassMsg)
	default:
		if welcomeImage != "" {
			reply := tgbotapi.NewPhoto(chatID, tgbotapi.FileID(welcomeImage))
			reply.Caption = welcomeText
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
			b.sendPhotoWithMarkdownFallback(chatID, reply)
		} else {
			reply := tgbotapi.NewMessage(chatID, welcomeText)
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
			b.sendChattableWithMarkdownFallback(chatID, reply)
		}
	}
}

func (b *Bot) resolveMenuAction(text string) (action string, customText string, btnURL string, btnStyle string, btnLabel string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", "", "", "", ""
	}
	for _, row := range b.getMenuLayout() {
		for _, btn := range row {
			if !btn.Enabled {
				continue
			}
			if strings.TrimSpace(btn.Label) == trimmed {
				return btn.Action, btn.Text, btn.URL, btn.Style, btn.Label
			}
		}
	}
	// Fallback to built-in default button labels so cached Telegram keyboards continue working
	switch trimmed {
	case BtnBuyService:
		return "buy_service", "", "", "", ""
	case BtnMySubscriptions:
		return "my_subscriptions", "", "", "", ""
	case BtnAccountInfo:
		return "account_info", "", "", "", ""
	case BtnTopUpBalance:
		return "top_up_balance", "", "", "", ""
	case BtnContactSupport:
		return "contact_support", "", "", "", ""
	case BtnClaimTrial:
		return "claim_trial", "", "", "", ""
	case BtnServerStatus:
		return "server_status", "", "", "", ""
	}
	return "", "", "", "", ""
}

func hashPhoneNumber(phone string) string {
	clean := strings.TrimSpace(phone)
	clean = strings.ReplaceAll(clean, " ", "")
	clean = strings.ReplaceAll(clean, "-", "")
	clean = strings.TrimPrefix(clean, "+")
	clean = strings.TrimPrefix(clean, "00")
	sum := sha256.Sum256([]byte(clean))
	return hex.EncodeToString(sum[:])
}

