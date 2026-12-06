package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reseller-bot/pkg/backend"
	"reseller-bot/pkg/config"
	"reseller-bot/pkg/db"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestBot_SyncBotConfigFromServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/reseller/hosting/bots/7/config" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{
			"code": 200,
			"msg": "success",
			"data": {
				"bot_id": 7,
				"welcome_text": "Rehydrated Welcome Text",
				"welcome_image": "file_welcome_rehydrated",
				"support_text": "Rehydrated Support Text",
				"support_image": "file_support_rehydrated",
				"required_channel": "@rehydrated_channel",
				"qr_enabled": true,
				"reminders_enabled": false,
				"tag_mappings": {"GER": "🇩🇪 Germany Superfast", "US": "🇺🇸 USA"},
				"staff_list": [{"telegram_id": 112233, "display_name": "Admin John", "added_at": 1700000000}]
			}
		}`))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	sqliteDB, err := db.NewDB(filepath.Join(tmpDir, "bot_sync.db"))
	if err != nil {
		t.Fatalf("Failed to initialize SQLite: %v", err)
	}
	defer sqliteDB.Close()

	client := backend.NewClient(server.URL, "rn_test_key", nil, false, 7)
	bot := &Bot{
		db:     sqliteDB,
		client: client,
		cfg:    &config.Config{BotID: 7},
	}

	// Run sync on fresh SQLite DB
	bot.syncBotConfigFromServer(context.Background())

	// Verify all settings rehydrated in SQLite
	welcomeText, err := sqliteDB.GetSetting("welcome_text")
	if err != nil || welcomeText != "Rehydrated Welcome Text" {
		t.Errorf("Expected welcome_text 'Rehydrated Welcome Text', got %q", welcomeText)
	}
	welcomeImg, _ := sqliteDB.GetSetting("welcome_image")
	if welcomeImg != "file_welcome_rehydrated" {
		t.Errorf("Expected welcome_image 'file_welcome_rehydrated', got %q", welcomeImg)
	}
	supportText, _ := sqliteDB.GetSetting("support_text")
	if supportText != "Rehydrated Support Text" {
		t.Errorf("Expected support_text 'Rehydrated Support Text', got %q", supportText)
	}
	requiredChan, _ := sqliteDB.GetSetting("required_channel")
	if requiredChan != "@rehydrated_channel" {
		t.Errorf("Expected required_channel '@rehydrated_channel', got %q", requiredChan)
	}
	qrEnabled, _ := sqliteDB.GetSetting("qr_enabled")
	if qrEnabled != "on" {
		t.Errorf("Expected qr_enabled 'on', got %q", qrEnabled)
	}
	remEnabled, _ := sqliteDB.GetSetting("reminders_enabled")
	if remEnabled != "off" {
		t.Errorf("Expected reminders_enabled 'off', got %q", remEnabled)
	}

	// Verify tag mappings rehydrated in SQLite
	tags, err := sqliteDB.GetAllTagMappings()
	if err != nil || len(tags) != 2 {
		t.Fatalf("Expected 2 tag mappings, got %v (err=%v)", tags, err)
	}
	if tags["GER"] != "🇩🇪 Germany Superfast" {
		t.Errorf("Expected tag mapping for GER to be '🇩🇪 Germany Superfast', got %q", tags["GER"])
	}

	// Verify staff list rehydrated in SQLite
	staff, err := sqliteDB.GetStaffList()
	if err != nil || len(staff) != 1 {
		t.Fatalf("Expected 1 staff member, got %v (err=%v)", staff, err)
	}
	if staff[0].TelegramID != 112233 || staff[0].DisplayName != "Admin John" {
		t.Errorf("Unexpected staff member: %+v", staff[0])
	}
	isStaff, _ := sqliteDB.IsStaff(112233)
	if !isStaff {
		t.Errorf("Expected user 112233 to be recognized as staff")
	}
}

func TestBot_SyncBotUsersFromServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/reseller/hosting/bots/7/users" {
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{
			"code": 200,
			"msg": "success",
			"data": {
				"list": [
					{"telegram_id": 555111, "user_id": 100, "created_at": 1700000000},
					{"telegram_id": 555222, "user_id": 101, "created_at": 1700000100},
					{"telegram_id": 555333, "user_id": 102, "created_at": 1700000200}
				]
			}
		}`))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	sqliteDB, err := db.NewDB(filepath.Join(tmpDir, "bot_users_sync.db"))
	if err != nil {
		t.Fatalf("Failed to initialize SQLite: %v", err)
	}
	defer sqliteDB.Close()

	client := backend.NewClient(server.URL, "rn_test_key", nil, false, 7)
	bot := &Bot{
		db:     sqliteDB,
		client: client,
		cfg:    &config.Config{BotID: 7},
	}

	// Verify database starts with zero users
	initialUsers, _ := sqliteDB.GetAllUsers()
	if len(initialUsers) != 0 {
		t.Fatalf("Expected 0 users initially, got %d", len(initialUsers))
	}

	// Run user rehydration
	bot.syncBotUsersFromServer(context.Background())

	// Verify all users are now present in SQLite
	rehydratedUsers, err := sqliteDB.GetAllUsers()
	if err != nil || len(rehydratedUsers) != 3 {
		t.Fatalf("Expected 3 rehydrated users, got %d (err=%v)", len(rehydratedUsers), err)
	}

	u1, err := sqliteDB.GetUser(555111)
	if err != nil || u1 == nil || u1.UserID != 100 {
		t.Errorf("Expected user 555111 to have UserID 100, got %+v", u1)
	}

	u3, err := sqliteDB.GetUser(555333)
	if err != nil || u3 == nil || u3.UserID != 102 {
		t.Errorf("Expected user 555333 to have UserID 102, got %+v", u3)
	}
}

func TestBot_PushBotConfigToBackend(t *testing.T) {
	var receivedBody backend.BotConfigUpdate
	var receivedMethod string
	var receivedPath string
	var wg sync.WaitGroup
	wg.Add(1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		receivedPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&receivedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"code": 200, "msg": "success", "data": {"bot_id": 7}}`))
		wg.Done()
	}))
	defer server.Close()

	client := backend.NewClient(server.URL, "rn_test_key", nil, false, 7)
	bot := &Bot{
		client: client,
		cfg:    &config.Config{BotID: 7},
	}

	newText := "Live Updated Welcome"
	bot.pushBotConfigToBackend(&backend.BotConfigUpdate{
		WelcomeText: &newText,
	})

	// Wait for async write-through goroutine to deliver
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Timeout waiting for pushBotConfigToBackend to complete")
	}

	if receivedMethod != "PUT" {
		t.Errorf("Expected PUT method, got %s", receivedMethod)
	}
	if receivedPath != "/v1/reseller/hosting/bots/7/config" {
		t.Errorf("Expected path /v1/reseller/hosting/bots/7/config, got %s", receivedPath)
	}
	if receivedBody.WelcomeText == nil || *receivedBody.WelcomeText != "Live Updated Welcome" {
		t.Errorf("Unexpected payload received: %+v", receivedBody)
	}
}

func TestFormatWelcomeMessage(t *testing.T) {
	// Default fallback when empty
	def := formatWelcomeMessage("", "Ali_Dev")
	if def == "" || def == "{name}" {
		t.Fatalf("expected non-empty default welcome message")
	}

	// Custom welcome message preserves special characters like @channel_name and replaces {name}
	custom := formatWelcomeMessage("سلام {name} عزیز!\nکانال ما: @my_vpn_channel", "Reza_99")
	if custom != "سلام Reza\\_99 عزیز!\nکانال ما: @my_vpn_channel" {
		t.Fatalf("unexpected formatted welcome message: %q", custom)
	}
}

func TestBot_SyncDeletionsAndDomainSettings(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if calls == 1 {
			w.Write([]byte(`{
				"code": 200,
				"msg": "success",
				"data": {
					"bot_id": 7,
					"effective_subscribe_domain": "sub.brand.com",
					"subscribe_path": "/api/subscribe",
					"max_topup_irt": 50000000,
					"tag_mappings": {"DE": "Germany", "US": "USA"},
					"staff_list": [{"telegram_id": 1001, "display_name": "Staff1", "added_at": 1700000000}, {"telegram_id": 1002, "display_name": "Staff2", "added_at": 1700000000}]
				}
			}`))
		} else {
			w.Write([]byte(`{
				"code": 200,
				"msg": "success",
				"data": {
					"bot_id": 7,
					"effective_subscribe_domain": "sub.brand.com",
					"subscribe_path": "/api/subscribe",
					"max_topup_irt": 50000000,
					"tag_mappings": {"DE": "Germany"},
					"staff_list": [{"telegram_id": 1001, "display_name": "Staff1", "added_at": 1700000000}]
				}
			}`))
		}
	}))
	defer server.Close()

	sqliteDB, err := db.NewDB(filepath.Join(t.TempDir(), "sync_del.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteDB.Close()

	bot := &Bot{
		db:     sqliteDB,
		client: backend.NewClient(server.URL, "rn_test_key", nil, false, 7),
		cfg:    &config.Config{BotID: 7},
	}

	bot.syncBotConfigFromServer(context.Background())
	if link := bot.getSubscribeLink("tok123"); link != "https://sub.brand.com/api/subscribe?token=tok123" {
		t.Fatalf("unexpected subscribe link: %q", link)
	}
	if statusURL := bot.getSubStatusPageURL("tok123"); statusURL != "https://sub.brand.com/sub/tok123" {
		t.Fatalf("unexpected status page URL: %q", statusURL)
	}
	if bot.getMaxTopupIRT() != 50000000 {
		t.Fatalf("expected max_topup_irt 50000000, got %d", bot.getMaxTopupIRT())
	}

	// Second sync removes US tag and staff 1002
	bot.syncBotConfigFromServer(context.Background())
	tags, _ := sqliteDB.GetAllTagMappings()
	if len(tags) != 1 || tags["US"] != "" {
		t.Fatalf("expected US tag removed, got %+v", tags)
	}
	if isStaff2, _ := sqliteDB.IsStaff(1002); isStaff2 {
		t.Fatalf("expected staff 1002 removed after sync")
	}
}

func TestBot_MenuLayoutAndTrialSync(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{
			"code": 200,
			"msg": "success",
			"data": {
				"bot_id": 7,
				"trial_enabled": true,
				"trial_traffic_bytes": 524288000,
				"trial_hours": 2,
				"trial_require_phone": true,
				"menu_layout": [
					[
						{"action": "buy_service", "label": "🛍️ Store", "enabled": true, "style": "primary", "icon_custom_emoji_id": "5368324170671202286"},
						{"action": "claim_trial", "label": "🎁 Free Test", "enabled": true, "style": "success"}
					],
					[
						{"action": "custom_text", "label": "📚 Guide", "enabled": true, "text": "Use Sing-Box", "style": "danger", "url": "https://t.me/archnet_support"}
					]
				],
				"menu_options": {
					"menu_mode": "inline_glass",
					"resize_keyboard": true,
					"is_persistent": true,
					"one_time_keyboard": false,
					"input_field_placeholder": "Choose an option..."
				},
				"message_templates": {
					"plan_detail": "🔥 *{plan_name}*\n📦 {traffic} | ⏳ {duration}\n💰 {price} ت | موجودی: {balance}"
				}
			}
		}`))
	}))
	defer server.Close()

	sqliteDB, err := db.NewDB(filepath.Join(t.TempDir(), "menu_sync.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteDB.Close()

	bot := &Bot{
		db:     sqliteDB,
		client: backend.NewClient(server.URL, "rn_test_key", nil, false, 7),
		cfg:    &config.Config{BotID: 7},
	}

	bot.syncBotConfigFromServer(context.Background())
	if !bot.isTrialEnabled() || !bot.isTrialPhoneRequired() {
		t.Fatalf("expected trial_enabled and trial_require_phone true")
	}

	act, customTxt, btnURL, btnStyle, _ := bot.resolveMenuAction("📚 Guide")
	if act != "custom_text" || customTxt != "Use Sing-Box" || btnURL != "https://t.me/archnet_support" || btnStyle != "danger" {
		t.Fatalf("unexpected resolved custom_text action: %q, %q, %q, %q", act, customTxt, btnURL, btnStyle)
	}
	act2, _, _, _, _ := bot.resolveMenuAction("🛍️ Store")
	if act2 != "buy_service" {
		t.Fatalf("expected buy_service, got %q", act2)
	}
	// Legacy fallback label still resolves
	act3, _, _, _, _ := bot.resolveMenuAction(BtnMySubscriptions)
	if act3 != "my_subscriptions" {
		t.Fatalf("expected fallback my_subscriptions, got %q", act3)
	}

	kb := bot.getMainMenuKeyboard(false)
	if len(kb.Keyboard) != 2 || len(kb.Keyboard[0]) != 2 || kb.Keyboard[0][0].Text != "🛍️ Store" {
		t.Fatalf("unexpected dynamic keyboard: %+v", kb.Keyboard)
	}
	if kb.Keyboard[0][0].Style != "primary" || kb.Keyboard[0][0].IconCustomEmojiID != "5368324170671202286" {
		t.Fatalf("expected style/icon_custom_emoji_id on button, got %+v", kb.Keyboard[0][0])
	}
	if kb.Keyboard[1][0].Style != "danger" {
		t.Fatalf("expected danger style on button, got %+v", kb.Keyboard[1][0])
	}
	if !kb.ResizeKeyboard || !kb.IsPersistent || kb.OneTimeKeyboard || kb.InputFieldPlaceholder != "Choose an option..." {
		t.Fatalf("unexpected menu options on reply keyboard: %+v", kb)
	}
	if bot.getMenuMode() != "inline_glass" {
		t.Fatalf("expected inline_glass menu mode, got %q", bot.getMenuMode())
	}
	glassKb := bot.getMainMenuInlineKeyboard(true)
	if len(glassKb.InlineKeyboard) != 3 || glassKb.InlineKeyboard[0][0].CallbackData != "menu_btn_0_0" || glassKb.InlineKeyboard[2][0].CallbackData != "menu_admin_panel" {
		t.Fatalf("unexpected glass inline menu keyboard: %+v", glassKb.InlineKeyboard)
	}
	rendered := bot.renderSectionMessage("plan_detail", "fallback", map[string]string{
		"plan_name": "20GB VIP",
		"traffic":   "20.00 GB",
		"duration":  "1 ماهه",
		"price":     "30,000",
		"balance":   "50,000 تومان",
	})
	if !strings.Contains(rendered, "🔥 *20GB VIP*") || !strings.Contains(rendered, "20.00 GB") {
	 t.Fatalf("unexpected rendered plan_detail template: %q", rendered)
	}
	rmMarkup := bot.getEffectiveMainReplyMarkup(false)
	if _, ok := rmMarkup.(tgbotapi.ReplyKeyboardRemove); !ok {
	 t.Fatalf("expected ReplyKeyboardRemove when menu_mode=inline_glass, got %T", rmMarkup)
	}

	ps := analyzeDownloadNodes([]backend.DownloadNode{
	 {NodeID: 1, Name: "DE IKEv2", Protocol: "ikev2"},
	 {NodeID: 2, Name: "US L2TP", Protocol: "l2tp"},
	 {NodeID: 3, Name: "IR SSH", Protocol: "ssh"},
	})
	if !ps.HasIKEv2 || !ps.HasL2TP || !ps.HasSSH {
	 t.Fatalf("expected IKEv2, L2TP, and SSH support detected, got %+v", ps)
	}
	protoKb := SubscriptionDetailKeyboardWithProtocols(10, ps, 1, "https://sub.example.com/sub/tok", "https://sub.example.com/api/subscribe?token=tok")
	foundNativeRow := false
	for _, r := range protoKb.InlineKeyboard {
	 if len(r) == 3 && r[0].CallbackData == "dl_ikev2_10_1" && r[1].CallbackData == "dl_l2tp_10_1" && r[2].CallbackData == "dl_ssh_10_1" {
	  foundNativeRow = true
	 }
	}
	if !foundNativeRow {
	 t.Fatalf("expected IKEv2/L2TP/SSH row on SubscriptionDetailKeyboardWithProtocols, got %+v", protoKb.InlineKeyboard)
	}

	// Verify menu navigation detection & insufficient balance keyboard
	if !bot.isMenuNavigationText(BtnBuyService) || !bot.isMenuNavigationText(BtnTopUpBalance) {
	 t.Fatalf("expected menu buttons to be recognized for state preemption")
	}
	if bot.isMenuNavigationText("my-custom-sub-name") {
	 t.Fatalf("did not expect arbitrary subscription name to be treated as menu navigation")
	}
	insKb := InsufficientBalanceInlineKeyboard()
	if len(insKb.InlineKeyboard) < 2 || insKb.InlineKeyboard[0][0].CallbackData != "cb_topup_balance" {
	 t.Fatalf("expected cb_topup_balance action in InsufficientBalanceInlineKeyboard, got %+v", insKb.InlineKeyboard)
	}

	subKb := SubscriptionDetailKeyboardWithActions(42, false, false, 1, "https://sub.example.com/sub/tok", "https://sub.example.com/api/subscribe?token=tok")
	if len(subKb.InlineKeyboard) == 0 || len(subKb.InlineKeyboard[0]) != 2 {
		t.Fatalf("expected copy_text + url buttons on top row, got %+v", subKb.InlineKeyboard)
	}
	if subKb.InlineKeyboard[0][0].CopyText == nil || subKb.InlineKeyboard[0][0].CopyText.Text != "https://sub.example.com/api/subscribe?token=tok" || subKb.InlineKeyboard[0][0].Style != "success" {
		t.Fatalf("unexpected copy_text inline button: %+v", subKb.InlineKeyboard[0][0])
	}
	if subKb.InlineKeyboard[0][1].URL != "https://sub.example.com/sub/tok" || subKb.InlineKeyboard[0][1].Style != "primary" {
		t.Fatalf("unexpected url inline button: %+v", subKb.InlineKeyboard[0][1])
	}

	listKb := SubscriptionsListKeyboard([]backend.SubscriptionItem{{ID: 1, Traffic: 1024}}, 1, 3, "fa")
	navRow := listKb.InlineKeyboard[len(listKb.InlineKeyboard)-1]
	if navRow[0].Disabled == nil || navRow[1].Disabled == nil || navRow[2].Style != "primary" {
		t.Fatalf("unexpected pagination inline button states: %+v", navRow)
	}
}
