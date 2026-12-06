package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"

	"reseller-bot/pkg/backend"
	"reseller-bot/pkg/db"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (b *Bot) sendChattableWithMarkdownFallback(chatID int64, msg tgbotapi.MessageConfig) {
	if _, err := b.api.Send(msg); err != nil {
		log.Printf("[Telegram] Markdown send failed for chat %d (%v), retrying as plain text", chatID, err)
		msg.ParseMode = ""
		if _, retryErr := b.api.Send(msg); retryErr != nil {
			log.Printf("[Telegram] Plain text send fallback failed for chat %d: %v", chatID, retryErr)
		}
	}
}

func (b *Bot) sendPhotoWithMarkdownFallback(chatID int64, photo tgbotapi.PhotoConfig) {
	if _, err := b.api.Send(photo); err != nil {
		log.Printf("[Telegram] Markdown photo send failed for chat %d (%v), retrying as plain text", chatID, err)
		photo.ParseMode = ""
		if _, retryErr := b.api.Send(photo); retryErr != nil {
			log.Printf("[Telegram] Plain text photo send fallback failed for chat %d: %v", chatID, retryErr)
		}
	}
}

func formatWelcomeMessage(templateText, userName string) string {
	text := strings.TrimSpace(templateText)
	if text == "" {
		text = MsgWelcome
	}
	return strings.ReplaceAll(text, "{name}", escapeMarkdown(userName))
}

func isFreeTextInputState(state UserState) bool {
	switch state {
	case StateAwaitingSupportTicket,
		StateAdminAwaitingSupportReply,
		StateAdminAwaitingBroadcast,
		StateAdminAwaitingWelcomeText,
		StateAdminAwaitingSupportText,
		StateAdminAwaitingPlanDescription,
		StateAdminAwaitingCardInstructions,
		StateAdminAwaitingRejectReason:
		return true
	}
	return false
}

func (b *Bot) isMenuNavigationText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	switch trimmed {
	case BtnBack,
		BtnAccountInfo,
		BtnBuyService,
		BtnMySubscriptions,
		BtnTopUpBalance,
		BtnContactSupport,
		BtnClaimTrial,
		BtnServerStatus,
		BtnAdminPanel,
		BtnAdminCardSettings,
		BtnAdminStaffSettings,
		BtnAdminChannelGate,
		BtnAdminQRToggle,
		BtnAdminReminderToggle,
		BtnAdminCoupons,
		BtnAdminPlansSettings, "📦 مدیریت پلانها", "📦 مدیریت پلان ها",
		BtnAdminTagSettings, "🏷️ مدیریت نام دسته ها":
		return true
	}
	action, _, _, _, _ := b.resolveMenuAction(trimmed)
	return action != ""
}

func (b *Bot) handleMessage(msg *tgbotapi.Message) {
	if msg == nil || msg.From == nil {
		return
	}
	chatID := msg.Chat.ID
	log.Printf("Received message from %d: %s", chatID, msg.Text)

	// Check if user is admin or staff
	isAdmin := b.isAdmin(chatID)
	isOwner := b.isOwner(chatID)

	// 1. Get or register user
	u, err := b.db.GetUser(chatID)
	if err != nil {
		log.Printf("DB error fetching user: %v", err)
		b.sendSimpleMessage(chatID, MsgGeneralError)
		return
	}

	if u == nil {
		// Register user on Core Backend
		firstName := msg.From.FirstName
		lastName := msg.From.LastName
		username := msg.From.UserName
		langCode := msg.From.LanguageCode
		if langCode == "" {
			langCode = "fa"
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		resp, err := b.client.RegisterUser(ctx, &backend.UserRegisterRequest{
			TelegramID:   chatID,
			FirstName:    firstName,
			LastName:     lastName,
			Username:     username,
			LanguageCode: langCode,
		})
		if err != nil {
			log.Printf("Backend register error for %d: %v", chatID, err)
			if backend.IsErrorCode(err, 60002) || strings.Contains(err.Error(), "60002") || strings.Contains(err.Error(), "SubscribeNotAvailable") {
				msg := tgbotapi.NewMessage(chatID, MsgNoResellerSubscriptionError)
				msg.ParseMode = tgbotapi.ModeMarkdown
				b.api.Send(msg)
			} else {
				b.sendSimpleMessage(chatID, MsgGeneralError)
			}
			return
		}

		u = &db.User{
			TelegramID: chatID,
			UserID:     resp.UserID,
			CreatedAt:  time.Now().Unix(),
		}
		if err := b.db.SaveUser(u); err != nil {
			log.Printf("DB error saving user %d: %v", chatID, err)
		}
	}

	// 2. Normalize top-level commands so /start, /admin, /menu, /cancel ALWAYS preempt stuck states
	msgText := msg.Text
	if msg.IsCommand() {
		switch strings.ToLower(msg.Command()) {
		case "start", "menu", "cancel":
			msgText = "/start"
		case "admin":
			msgText = "/admin"
		}
	} else if strings.HasPrefix(strings.TrimSpace(msg.Text), "/start") {
		msgText = "/start"
	}

	if msgText == "/start" || msgText == "/admin" {
		b.session.Clear(chatID)
	} else {
		// 3. Handle state-based inputs unless user tapped a main menu navigation button
		sess := b.session.Get(chatID)
		if sess.State != StateNone {
			if msg.Text != BtnBack && !isFreeTextInputState(sess.State) && b.isMenuNavigationText(msg.Text) {
				b.session.Clear(chatID)
			} else {
				b.handleStateMessage(msg, u, sess, isAdmin)
				return
			}
		}
	}

	// 4. Handle commands & standard menu buttons
	switch msgText {
	case "/start", BtnBack:
		b.session.Clear(chatID)
		args := strings.TrimSpace(msg.CommandArguments())

		// Ensure user is synced with backend bot-scoped user ID on /start
		if msgText == "/start" {
			syncCtx, syncCancel := context.WithTimeout(context.Background(), 5*time.Second)
			syncResp, syncErr := b.client.RegisterUser(syncCtx, &backend.UserRegisterRequest{
				TelegramID:   chatID,
				FirstName:    msg.From.FirstName,
				LastName:     msg.From.LastName,
				Username:     msg.From.UserName,
				LanguageCode: msg.From.LanguageCode,
			})
			syncCancel()
			if syncErr == nil && syncResp != nil && syncResp.UserID > 0 {
				if u == nil || u.UserID != syncResp.UserID {
					u = &db.User{
						TelegramID: chatID,
						UserID:     syncResp.UserID,
						CreatedAt:  time.Now().Unix(),
					}
					_ = b.db.SaveUser(u)
				}
			}
		}

		// Handle pair/login code authentication: /start login_123456
		if strings.HasPrefix(args, "login_") || strings.HasPrefix(args, "pair_") {
			codeDigits := strings.TrimPrefix(strings.TrimPrefix(args, "login_"), "pair_")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			verifyResp, err := b.client.VerifyPairCode(ctx, codeDigits, chatID)
			if err == nil && verifyResp != nil && verifyResp.Status {
				b.addAdminChatID(chatID)
				isAdmin = true
				isOwner = true
				b.sendSimpleMessage(chatID, "👑 شما به عنوان مدیر اصلی این ربات ثبت شدید.")
			} else {
				b.sendSimpleMessage(chatID, "❌ کد ورود منقضی شده یا نامعتبر است.")
			}
		}

		name := msg.From.FirstName
		if name == "" {
			name = "Co Worker"
		} else if msg.From.LastName != "" {
			name += " " + msg.From.LastName
		}

		welcomeText, _ := b.db.GetSetting("welcome_text")
		welcomeText = formatWelcomeMessage(welcomeText, name)
		welcomeImage, _ := b.db.GetSetting("welcome_image")
		b.sendWelcomeMenu(chatID, isAdmin, welcomeText, welcomeImage)

	case BtnAccountInfo:
		b.handleAccountInfo(chatID)

	case BtnBuyService:
		b.handleBuyService(chatID)

	case BtnMySubscriptions:
		if !b.checkChannelGate(chatID) {
			return
		}
		b.renderSubscriptionsListPage(chatID, 0, 1, msg.From)

	case BtnTopUpBalance:
		if !b.checkChannelGate(chatID) {
			return
		}
		b.handleTopUp(chatID, msg.From)

	case BtnContactSupport:
		b.handleSupportMenu(chatID, isAdmin)

	case BtnClaimTrial:
		b.handleClaimTrial(chatID, u, isAdmin)

	case BtnServerStatus:
		b.handleServerStatus(chatID, u)

	case BtnAdminPanel, "/admin":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminPanelWelcome)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
		b.api.Send(reply)

	case BtnAdminCardSettings:
		if !isOwner {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_owner_only"))
			return
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingCardNumber)
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingCardNumber)

	case BtnAdminStaffSettings:
		if !isOwner {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_owner_only"))
			return
		}
		staffList, _ := b.db.GetStaffList()
		reply := tgbotapi.NewMessage(chatID, Tr(getLang(msg.From), "staff_menu"))
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = StaffInlineKeyboard(staffList)
		b.api.Send(reply)

	case BtnAdminChannelGate:
		if !isOwner {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_owner_only"))
			return
		}
		currentChannel, _ := b.db.GetSetting("required_channel")
		if currentChannel == "" {
			currentChannel = "غیرفعال"
		}
		reply := tgbotapi.NewMessage(chatID, Tr(getLang(msg.From), "channel_gate_settings", currentChannel))
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingChannel)

	case BtnAdminQRToggle:
		if !isOwner {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_owner_only"))
			return
		}
		currentQR, _ := b.db.GetSetting("qr_enabled")
		var qrOn bool
		if currentQR == "off" {
			_ = b.db.SetSetting("qr_enabled", "on")
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "qr_toggled_on"))
			qrOn = true
		} else {
			_ = b.db.SetSetting("qr_enabled", "off")
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "qr_toggled_off"))
			qrOn = false
		}
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{QREnabled: &qrOn})

	case BtnAdminReminderToggle:
		if !isOwner {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_owner_only"))
			return
		}
		currentRem, _ := b.db.GetSetting("reminders_enabled")
		var remOn bool
		if currentRem == "off" {
			_ = b.db.SetSetting("reminders_enabled", "on")
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "reminders_toggled_on"))
			remOn = true
		} else {
			_ = b.db.SetSetting("reminders_enabled", "off")
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "reminders_toggled_off"))
			remOn = false
		}
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{RemindersEnabled: &remOn})

	case BtnAdminCoupons:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cResp, err := b.client.GetResellerCoupons(ctx, 1, 50, "")
		if err != nil || cResp == nil {
			b.sendSimpleMessage(chatID, FormatBackendError(err))
			return
		}
		reply := tgbotapi.NewMessage(chatID, "🎟️ *مدیریت کدهای تخفیف:*\n\nبرای تغییر وضعیت روی 🔄، برای حذف روی ❌ و برای ساخت کد جدید روی دکمه زیر کلیک کنید.")
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminCouponsInlineKeyboard(cResp.List)
		b.api.Send(reply)

	case BtnAdminPlansSettings, "📦 مدیریت پلانها", "📦 مدیریت پلان ها":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil || apiResp == nil {
			log.Printf("[BtnAdminPlansSettings] GetResellerSubscribeList error for %d: %v", chatID, err)
			b.sendSimpleMessage(chatID, fmt.Sprintf("❌ خطای ارتباط با سرور backend:\n`%v`", err))
			return
		}
		var filteredList []backend.ResellerSubscribePlan
		for _, p := range apiResp.List {
			if b.cfg.BotID > 0 && p.BotID > 0 && p.BotID != b.cfg.BotID {
				continue
			}
			filteredList = append(filteredList, p)
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminPlansList)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminPlansInlineKeyboard(filteredList)
		b.api.Send(reply)

	case BtnAdminWelcomeSettings, "📝 مدیریت پیام خوشآمد", "📝 مدیریت پیام خوش آمد":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminWelcomeSettingsMenu)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminWelcomeSettingsKeyboard()
		b.api.Send(reply)

	case BtnAdminEditWelcomeText, "✏️ ویرایش متن خوشآمد", "✏️ ویرایش متن خوش آمد":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingWelcomeText)
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingWelcomeText)

	case BtnAdminChangeWelcomeImg, "🖼️ تغییر عکس خوشآمد", "🖼️ تغییر عکس خوش آمد":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, "🖼️ لطفاً تصویر جدید پیام خوش‌آمدگویی را ارسال نمایید:")
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingWelcomeImage)

	case BtnAdminDelWelcomeImg, "❌ حذف عکس خوشآمد", "❌ حذف عکس خوش آمد":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		_ = b.db.SetSetting("welcome_image", "")
		emptyWelcomeImg := ""
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{WelcomeImage: &emptyWelcomeImg})
		reply := tgbotapi.NewMessage(chatID, "✅ تصویر پیام خوش‌آمدگویی با موفقیت حذف شد.")
		reply.ReplyMarkup = AdminWelcomeSettingsKeyboard()
		b.api.Send(reply)

	case BtnAdminSupportSettings:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminSupportSettingsMenu)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminSupportSettingsKeyboard()
		b.api.Send(reply)

	case BtnAdminEditSupportText:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingSupportText)
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingSupportText)

	case BtnAdminChangeSupportImg:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingSupportImg)
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingSupportImage)

	case BtnAdminDelSupportImg:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		_ = b.db.SetSetting("support_image", "")
		emptySupportImg := ""
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{SupportImage: &emptySupportImg})
		reply := tgbotapi.NewMessage(chatID, MsgAdminSupportImgDeleted)
		reply.ReplyMarkup = AdminSupportSettingsKeyboard()
		b.api.Send(reply)

	case BtnAdminStats:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		dash, dErr := b.client.GetResellerDashboard(ctx)
		pools, pErr := b.client.GetResellerSubscriptions(ctx)
		if dErr != nil || dash == nil {
			b.sendSimpleMessage(chatID, FormatBackendError(dErr))
			return
		}
		var sb strings.Builder
		sb.WriteString("📊 *گزارش وضعیت پنل نمایندگی*\n\n")
		sb.WriteString(fmt.Sprintf("• حجم کل استخرها: *%s*\n", FormatTraffic(dash.TrafficTotal)))
		sb.WriteString(fmt.Sprintf("• حجم باقی‌مانده: *%s*\n", FormatTraffic(dash.TrafficRemaining)))
		sb.WriteString(fmt.Sprintf("• حجم مصرف‌شده: *%s*\n", FormatTraffic(dash.TrafficUsed)))
		userLim := "نامحدود"
		if dash.UserLimit > 0 {
			userLim = fmt.Sprintf("%d", dash.UserLimit)
		}
		sb.WriteString(fmt.Sprintf("• کاربران: *%d / %s*\n", dash.UserCount, userLim))
		sb.WriteString(fmt.Sprintf("• اشتراک‌های فعال: *%d*\n", dash.ActiveClients))
		sb.WriteString(fmt.Sprintf("• کاربران آنلاین: *%d*\n", dash.OnlineUsers))
		if pErr == nil && len(pools) > 0 {
			sb.WriteString("\n📦 *استخرهای فعال:*\n")
			for _, p := range pools {
				if p.Status != 1 {
					continue
				}
				exp := "نامحدود"
				if p.ExpireAt > 0 {
					exp = time.Unix(p.ExpireAt, 0).Format("2006-01-02")
				}
				name := p.PackageName
				if name == "" {
					name = fmt.Sprintf("Pool #%d", p.ID)
				}
				sb.WriteString(fmt.Sprintf("- `#%d` %s: *%s* / %s (انقضا: %s)\n",
					p.ID, escapeMarkdown(name), FormatTraffic(p.Traffic), FormatTraffic(p.TrafficTotal), exp))
			}
		}
		reply := tgbotapi.NewMessage(chatID, sb.String())
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminMenuKeyboard(isOwner)
		b.sendChattableWithMarkdownFallback(chatID, reply)

	case BtnAdminManageUser:
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		reply := tgbotapi.NewMessage(chatID, "👤 *مدیریت کاربر*\n\nلطفاً شناسه عددی تلگرام یا شناسه کاربری سیستم (یا ایمیل/نام اشتراک) را ارسال کنید:")
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingUserLookup)

	case BtnAdminBroadcast:
		if !isOwner {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_owner_only"))
			return
		}
		reply := tgbotapi.NewMessage(chatID, "📢 *ارسال پیام همگانی*\n\nمتن پیام مورد نظر خود را جهت ارسال به تمام کاربران ربات بنویسید:")
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAdminAwaitingBroadcast)

	case BtnAdminTagSettings, "🏷️ مدیریت نام دسته ها":
		if !isAdmin {
			b.sendSimpleMessage(chatID, "⚠️ شما دسترسی به این بخش را ندارید.")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil || apiResp == nil {
			log.Printf("[BtnAdminTagSettings] GetResellerSubscribeList error for %d: %v", chatID, err)
			b.sendSimpleMessage(chatID, fmt.Sprintf("❌ خطای ارتباط با سرور backend:\n`%v`", err))
			return
		}
		tagMap := make(map[string]bool)
		var tagItems []TagItem
		for _, plan := range apiResp.List {
			tags := plan.NodeTags
			if len(tags) == 0 {
				tags = []string{"عمومی"}
			}
			for _, tag := range tags {
				tag = strings.TrimSpace(tag)
				if tag != "" && !tagMap[tag] {
					tagMap[tag] = true
					display, _ := b.db.GetTagMapping(tag)
					if display == "" {
						display = tag
					}
					tagItems = append(tagItems, TagItem{Original: tag, Display: display})
				}
			}
		}
		reply := tgbotapi.NewMessage(chatID, "🏷️ *مدیریت نام دسته‌ها*\n\nبرای تغییر نام نمایشی هر دسته، روی آن کلیک کنید:")
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminTagsInlineKeyboard(tagItems)
		b.api.Send(reply)

	default:
		if action, customText, btnURL, btnStyle, btnLabel := b.resolveMenuAction(msg.Text); action != "" {
			b.executeMenuAction(chatID, u, msg.From, isAdmin, action, customText, btnURL, btnStyle, btnLabel)
			return
		}
		reply := tgbotapi.NewMessage(chatID, "لطفاً یک گزینه از منوی زیر را انتخاب کنید:")
		if b.getMenuMode() == "inline_glass" {
			reply.ReplyMarkup = b.getMainMenuInlineKeyboard(isAdmin)
		} else {
			reply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
		}
		b.api.Send(reply)
	}
}

func (b *Bot) executeMenuAction(chatID int64, u *db.User, from *tgbotapi.User, isAdmin bool, action, customText, btnURL, btnStyle, btnLabel string) {
	switch action {
	case "buy_service":
		b.handleBuyService(chatID)
	case "my_subscriptions":
		if b.checkChannelGate(chatID) {
			b.renderSubscriptionsListPage(chatID, 0, 1, from)
		}
	case "account_info":
		b.handleAccountInfo(chatID)
	case "top_up_balance":
		if b.checkChannelGate(chatID) {
			b.handleTopUp(chatID, from)
		}
	case "contact_support":
		b.handleSupportMenu(chatID, isAdmin)
	case "claim_trial":
		b.handleClaimTrial(chatID, u, isAdmin)
	case "server_status":
		b.handleServerStatus(chatID, u)
	case "support_ticket":
		b.session.SetState(chatID, StateAwaitingSupportTicket)
		reply := tgbotapi.NewMessage(chatID, "💬 پیام یا سوال خود را برای تیم پشتیبانی ارسال کنید:")
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
	case "custom_text":
		if strings.TrimSpace(customText) != "" || strings.TrimSpace(btnURL) != "" {
			txt := strings.TrimSpace(customText)
			if txt == "" {
				txt = btnLabel
			}
			if inlineKb := CustomReplyInlineKeyboard(btnLabel, btnURL, btnStyle); inlineKb != nil {
				reply := tgbotapi.NewMessage(chatID, txt)
				reply.ParseMode = tgbotapi.ModeMarkdown
				reply.ReplyMarkup = *inlineKb
				b.sendChattableWithMarkdownFallback(chatID, reply)
			} else {
				reply := tgbotapi.NewMessage(chatID, txt)
				reply.ParseMode = tgbotapi.ModeMarkdown
				reply.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
				b.sendChattableWithMarkdownFallback(chatID, reply)
			}
		}
	}
}

func (b *Bot) handleAccountInfo(chatID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resp, err := b.client.RegisterUser(ctx, &backend.UserRegisterRequest{
		TelegramID: chatID,
	})
	if err != nil {
		log.Printf("Backend info fetch error: %v", err)
		msg := tgbotapi.NewMessage(chatID, FormatBackendError(err))
		msg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(msg)
		return
	}

	rate := b.rateMgr.GetRate(ctx, b.client)
	formattedBalance := FormatUserBalance(getUserBalance(resp), rate)
	defaultText := fmt.Sprintf(MsgAccountInfo, chatID, resp.UserID, formattedBalance)
	text := b.renderSectionMessage("account_info", defaultText, map[string]string{
		"telegram_id": fmt.Sprintf("%d", chatID),
		"user_id":     fmt.Sprintf("%d", resp.UserID),
		"balance":     formattedBalance,
	})
	reply := tgbotapi.NewMessage(chatID, text)
	reply.ParseMode = tgbotapi.ModeMarkdown
	reply.ReplyMarkup = AccountActionsKeyboard()
	b.sendChattableWithMarkdownFallback(chatID, reply)
}

func (b *Bot) handleTopUp(chatID int64, from *tgbotapi.User) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	methods, err := b.client.GetPaymentMethods(ctx)
	var enabledMethods []backend.PaymentMethodItem
	if err == nil {
		for _, m := range methods {
			if m.Enable {
				enabledMethods = append(enabledMethods, m)
			}
		}
	}

	if len(enabledMethods) == 0 {
		card, err := b.client.GetPaymentCard(ctx, b.cfg.BotID)
		if err != nil || card == nil || !card.Enabled || strings.TrimSpace(card.CardNumber) == "" {
			b.sendSimpleMessage(chatID, Tr(getLang(from), "payments_unavailable"))
			return
		}

		defaultText := fmt.Sprintf(MsgTopUpCardInfo, card.CardNumber, card.CardOwner)
		text := b.renderSectionMessage("topup_card", defaultText, map[string]string{
			"card_number":  card.CardNumber,
			"card_owner":   card.CardOwner,
			"bank_name":    card.BankName,
			"instructions": card.Instructions,
		})
		reply := tgbotapi.NewMessage(chatID, text)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAwaitingAmount)
		return
	}

	if len(enabledMethods) == 1 {
		m := enabledMethods[0]
		if m.Platform == "CardToCard" {
			card, err := b.client.GetPaymentCard(ctx, b.cfg.BotID)
			if err == nil && card != nil && card.Enabled && strings.TrimSpace(card.CardNumber) != "" {
				defaultText := fmt.Sprintf(MsgTopUpCardInfo, card.CardNumber, card.CardOwner)
				text := b.renderSectionMessage("topup_card", defaultText, map[string]string{
					"card_number":  card.CardNumber,
					"card_owner":   card.CardOwner,
					"bank_name":    card.BankName,
					"instructions": card.Instructions,
				})
				reply := tgbotapi.NewMessage(chatID, text)
				reply.ParseMode = tgbotapi.ModeMarkdown
				reply.ReplyMarkup = BackKeyboard()
				b.api.Send(reply)
				b.session.SetState(chatID, StateAwaitingAmount)
				return
			}
		} else {
			name := m.Name
			if name == "" {
				name = m.Platform
			}
			b.session.SetSelectedPayment(chatID, m.ID, name, m.Platform)
			b.session.SetState(chatID, StateAwaitingGatewayAmount)

			text := fmt.Sprintf("💳 پرداخت آنلاین از طریق *%s*\n\nلطفاً مبلغ مورد نظر برای افزایش موجودی را به تومان وارد کنید:\n(مثلاً: 50000)", name)
			reply := tgbotapi.NewMessage(chatID, text)
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = BackKeyboard()
			b.api.Send(reply)
			return
		}
	}

	text := "💳 لطفاً روش پرداخت مورد نظر خود را انتخاب کنید:"
	reply := tgbotapi.NewMessage(chatID, text)
	reply.ReplyMarkup = PaymentMethodSelectionKeyboard(enabledMethods)
	b.api.Send(reply)
}

func (b *Bot) handleSupportMenu(chatID int64, isAdmin bool) {
	supportText, _ := b.db.GetSetting("support_text")
	if supportText == "" {
		supportText = MsgContactSupportText
	}
	supportImage, _ := b.db.GetSetting("support_image")
	if supportImage != "" {
		reply := tgbotapi.NewPhoto(chatID, tgbotapi.FileID(supportImage))
		reply.Caption = supportText
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = SupportActionsKeyboard()
		b.sendPhotoWithMarkdownFallback(chatID, reply)
	} else {
		reply := tgbotapi.NewMessage(chatID, supportText)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = SupportActionsKeyboard()
		b.sendChattableWithMarkdownFallback(chatID, reply)
	}
}

func (b *Bot) handleClaimTrial(chatID int64, u *db.User, isAdmin bool) {
	if !b.checkChannelGate(chatID) {
		return
	}
	if !b.isTrialEnabled() {
		b.sendSimpleMessage(chatID, "⚠️ در حال حاضر دریافت اشتراک تست رایگان غیرفعال است.")
		return
	}
	if b.isTrialPhoneRequired() {
		b.session.SetState(chatID, StateAwaitingTrialPhone)
		reply := tgbotapi.NewMessage(chatID, "📱 جهت جلوگیری از سوءاستفاده و دریافت اشتراک تست رایگان، لطفاً با دکمه زیر شماره موبایل تلگرام خود را به اشتراک بگذارید:")
		reply.ReplyMarkup = SharePhoneKeyboard()
		b.api.Send(reply)
		return
	}
	b.executeTrialClaim(chatID, u, isAdmin, "")
}

func (b *Bot) executeTrialClaim(chatID int64, u *db.User, isAdmin bool, phoneHash string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var userID int64
	if u != nil {
		userID = u.UserID
	}
	resp, err := b.client.ClaimTrial(ctx, &backend.ClaimTrialRequest{
		UserID:     userID,
		TelegramID: chatID,
		BotID:      b.cfg.BotID,
		PhoneHash:  phoneHash,
	})
	if err != nil {
		reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
		b.sendChattableWithMarkdownFallback(chatID, reply)
		return
	}

	subLink := b.getSubscribeLink(resp.Token)
	statusURL := b.getSubStatusPageURL(resp.Token)
	expStr := time.UnixMilli(resp.ExpireTime).Format("2006-01-02 15:04")
	defaultTxt := fmt.Sprintf("🎁 *اشتراک تست رایگان شما فعال شد!*\n\n• حجم: *%s*\n• انقضا: *%s*\n\nلینک اتصال:\n```\n%s\n```",
		FormatTraffic(resp.Traffic), expStr, subLink)
	txt := b.renderSectionMessage("trial_success", defaultTxt, map[string]string{
		"traffic":     FormatTraffic(resp.Traffic),
		"expire_date": expStr,
		"sub_link":    subLink,
	})
	kb := SubscriptionDetailKeyboardWithActions(resp.UserSubscribeID, false, false, 1, statusURL, subLink)

	menuReset := tgbotapi.NewMessage(chatID, "✅ سرویس تست با موفقیت ساخته شد:")
	menuReset.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
	b.api.Send(menuReset)
	b.sendSubscriptionMessage(chatID, txt, subLink, kb)
}

func (b *Bot) handleServerStatus(chatID int64, u *db.User) {
	if u == nil {
		b.sendSimpleMessage(chatID, MsgGeneralError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subs, err := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 5)
	if err != nil || subs == nil || len(subs.List) == 0 {
		b.sendSimpleMessage(chatID, "📭 برای مشاهده وضعیت سرورهای خود ابتدا یک اشتراک یا تست دریافت کنید.")
		return
	}
	conns, err := b.client.GetSubConnections(ctx, subs.List[0].ID)
	if err != nil || conns == nil || len(conns.Servers) == 0 {
		b.sendSimpleMessage(chatID, "⚠️ اطلاعات سرور در حال حاضر در دسترس نیست.")
		return
	}
	var sb strings.Builder
	sb.WriteString("📡 *وضعیت سرورهای اشتراک شما:*\n\n")
	for _, srv := range conns.Servers {
		dot := "🟢 آنلاین"
		if !srv.Online {
			dot = "🔴 آفلاین"
		}
		sb.WriteString(fmt.Sprintf("• %s — %s\n", escapeMarkdown(srv.Name), dot))
	}
	reply := tgbotapi.NewMessage(chatID, sb.String())
	reply.ParseMode = tgbotapi.ModeMarkdown
	b.sendChattableWithMarkdownFallback(chatID, reply)
}

func (b *Bot) checkChannelGate(chatID int64) bool {
	if b.isAdmin(chatID) {
		return true
	}

	requiredChannel, err := b.db.GetSetting("required_channel")
	if err != nil || strings.TrimSpace(requiredChannel) == "" {
		return true
	}

	requiredChannel = strings.TrimSpace(requiredChannel)
	chatMemberConfig := tgbotapi.GetChatMemberConfig{
		ChatConfigWithUser: tgbotapi.ChatConfigWithUser{
			SuperGroupUsername: requiredChannel,
			UserID:             chatID,
		},
	}

	member, err := b.api.GetChatMember(chatMemberConfig)
	if err != nil {
		log.Printf("Telegram API warning during channel membership check for %d in %s: %v", chatID, requiredChannel, err)
		return true
	}

	switch member.Status {
	case "creator", "administrator", "member":
		return true
	default:
		u, _ := b.db.GetUser(chatID)
		var userObj *tgbotapi.User
		if u != nil {
			userObj = &tgbotapi.User{ID: chatID}
		}
		defaultMsg := Tr(getLang(userObj), "channel_gate_required", requiredChannel)
		msgText := b.renderSectionMessage("channel_gate", defaultMsg, map[string]string{
			"channel": requiredChannel,
		})
		reply := tgbotapi.NewMessage(chatID, msgText)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = ChannelGateInlineKeyboard(requiredChannel)
		b.api.Send(reply)
		return false
	}
}

func (b *Bot) handleStateMessage(msg *tgbotapi.Message, u *db.User, sess *Session, isAdmin bool) {
	chatID := msg.Chat.ID

	// Check if user decided to go back
	if msg.Text == BtnBack {
		previousState := sess.State
		b.session.Clear(chatID)
		isAdminFlow := isAdmin && strings.HasPrefix(string(previousState), "admin_")
		if isAdminFlow {
			welcomeMsg := tgbotapi.NewMessage(chatID, "بازگشت:")
			if previousState == StateAdminAwaitingWelcomeText || previousState == StateAdminAwaitingWelcomeImage {
				welcomeMsg.ReplyMarkup = AdminWelcomeSettingsKeyboard()
			} else if previousState == StateAdminAwaitingSupportText || previousState == StateAdminAwaitingSupportImage {
				welcomeMsg.ReplyMarkup = AdminSupportSettingsKeyboard()
			} else {
				welcomeMsg.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
			}
			b.api.Send(welcomeMsg)
			return
		}
		if b.getMenuMode() == "inline_glass" {
			b.clearReplyKeyboardIfGlass(chatID)
			menuMsg := tgbotapi.NewMessage(chatID, "بازگشت به منوی اصلی:")
			menuMsg.ReplyMarkup = b.getMainMenuInlineKeyboard(isAdmin)
			b.api.Send(menuMsg)
			return
		}
		welcomeMsg := tgbotapi.NewMessage(chatID, "بازگشت:")
		welcomeMsg.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
		b.api.Send(welcomeMsg)
		return
	}

	switch sess.State {
	case StateAwaitingTrialPhone:
		if msg.Contact == nil || msg.Contact.UserID != chatID || strings.TrimSpace(msg.Contact.PhoneNumber) == "" {
			reply := tgbotapi.NewMessage(chatID, "⚠️ لطفاً حتماً از طریق دکمه «📱 ارسال شماره موبایل» شماره حساب تلگرام خودتان را ارسال کنید:")
			reply.ReplyMarkup = SharePhoneKeyboard()
			b.api.Send(reply)
			return
		}
		b.session.Clear(chatID)
		b.executeTrialClaim(chatID, u, isAdmin, hashPhoneNumber(msg.Contact.PhoneNumber))
		return

	case StateAwaitingSupportTicket:
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			text = strings.TrimSpace(msg.Caption)
		}
		if text == "" && len(msg.Photo) == 0 {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً متن پیام یا تصویر خود را ارسال کنید:")
			return
		}
		b.session.Clear(chatID)
		userLabel := msg.From.FirstName
		if msg.From.UserName != "" {
			userLabel += " (@" + msg.From.UserName + ")"
		}
		var createdTicketID int64
		tCtx, tCancel := context.WithTimeout(context.Background(), 10*time.Second)
		titleRunes := []rune(text)
		title := text
		if len(titleRunes) > 60 {
			title = string(titleRunes[:60]) + "..."
		}
		if title == "" {
			title = "Telegram Support Message"
		}
		tResp, tErr := b.client.CreateResellerTicket(tCtx, &backend.CreateResellerTicketRequest{
			UserID:      u.UserID,
			TelegramID:  chatID,
			BotID:       b.cfg.BotID,
			Title:       title,
			Description: text,
		})
		tCancel()
		if tErr == nil && tResp != nil {
			createdTicketID = tResp.ID
		}
		ticketTag := ""
		if createdTicketID > 0 {
			ticketTag = fmt.Sprintf("\n• شماره تیکت: `#%d`", createdTicketID)
		}
		adminMsg := fmt.Sprintf("📩 *پیام پشتیبانی جدید*\n\n• کاربر: %s\n• شناسه تلگرام: `%d`%s\n\n%s",
			escapeMarkdown(userLabel), chatID, ticketTag, escapeMarkdown(text))
		for _, adminID := range b.getAllAdminIDs() {
			if len(msg.Photo) > 0 {
				p := tgbotapi.NewPhoto(adminID, tgbotapi.FileID(msg.Photo[len(msg.Photo)-1].FileID))
				p.Caption = adminMsg
				p.ParseMode = tgbotapi.ModeMarkdown
				p.ReplyMarkup = AdminReplyToUserKeyboard(chatID, createdTicketID)
				b.sendPhotoWithMarkdownFallback(adminID, p)
			} else {
				m := tgbotapi.NewMessage(adminID, adminMsg)
				m.ParseMode = tgbotapi.ModeMarkdown
				m.ReplyMarkup = AdminReplyToUserKeyboard(chatID, createdTicketID)
				b.sendChattableWithMarkdownFallback(adminID, m)
			}
		}
		okReply := tgbotapi.NewMessage(chatID, "✅ پیام شما برای تیم پشتیبانی ارسال شد. به محض پاسخگویی به شما اطلاع داده می‌شود.")
		okReply.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
		b.api.Send(okReply)
		return

	case StateAdminAwaitingSupportReply:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		replyText := strings.TrimSpace(msg.Text)
		if replyText == "" {
			b.sendSimpleMessage(chatID, "⚠️ متن پاسخ نمی‌تواند خالی باشد:")
			return
		}
		targetChat := sess.ReplyTargetChatID
		ticketID := sess.ReplyTicketID
		b.session.Clear(chatID)
		if ticketID > 0 {
			fCtx, fCancel := context.WithTimeout(context.Background(), 8*time.Second)
			// Use From="Bot" so backend saves the follow without sending a duplicate Telegram message (bot sends directly below)
			_ = b.client.CreateResellerTicketFollow(fCtx, &backend.CreateResellerTicketFollowRequest{
				TicketID: ticketID,
				From:     "Bot",
				Type:     1,
				Content:  replyText,
			})
			fCancel()
		}
		userMsg := tgbotapi.NewMessage(targetChat, fmt.Sprintf("💬 *پاسخ پشتیبانی:*\n\n%s", escapeMarkdown(replyText)))
		userMsg.ParseMode = tgbotapi.ModeMarkdown
		b.sendChattableWithMarkdownFallback(targetChat, userMsg)
		confirm := tgbotapi.NewMessage(chatID, fmt.Sprintf("✅ پاسخ شما برای کاربر `%d` ارسال شد.", targetChat))
		confirm.ParseMode = tgbotapi.ModeMarkdown
		confirm.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
		b.api.Send(confirm)
		return
	// Client States
	case StateAwaitingSubCustomName:
		if !b.session.TryLock(chatID) {
			return
		}
		defer b.session.Unlock(chatID)

		customName := strings.TrimSpace(msg.Text)
		if customName == "-" || customName == "" {
			customName = fmt.Sprintf("%s %s-%04d", sess.PurchasingPlanName, time.Now().Format("2006-01-02"), time.Now().UnixNano()%10000)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		expiredAt := calculateExpiryMs(sess.PurchasingUnitTime)
		subResp, err := b.client.CreateSubscription(ctx, &backend.SubscribeRequest{
			UserID:            u.UserID,
			SubscribeID:       int(sess.PurchasingPlanID),
			CustomName:        customName,
			ExpiredAt:         expiredAt,
			ChargeFromBalance: true,
			Coupon:            sess.PurchasingCouponCode,
		})
		if err != nil {
			log.Printf("CreateSubscription backend error: %v", err)
			if backend.IsErrorCode(err, 60003) || strings.Contains(err.Error(), "already exists") {
				reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
				reply.ParseMode = tgbotapi.ModeMarkdown
				reply.ReplyMarkup = BackKeyboard()
				b.api.Send(reply)
				return
			}
			purchasingPlanID := sess.PurchasingPlanID
			purchasingCoupon := sess.PurchasingCouponCode
			b.session.Clear(chatID)

			if backend.IsErrorCode(err, 20005) {
				rate := b.rateMgr.GetRate(ctx, b.client)
				userRegisterResp, _ := b.client.RegisterUser(ctx, &backend.UserRegisterRequest{TelegramID: chatID})
				var userBal int64
				if userRegisterResp != nil {
					userBal = getUserBalance(userRegisterResp)
				}
				apiResp, _ := b.client.GetResellerSubscribeList(ctx, 1, 100)
				var planPrice int64
				if apiResp != nil {
					for _, p := range apiResp.List {
						if p.ID == purchasingPlanID {
							planPrice = p.UnitPrice
							break
						}
					}
				}
				if strings.TrimSpace(purchasingCoupon) != "" {
					if vc, vErr := b.client.ValidateCoupon(ctx, &backend.ValidateCouponRequest{
						Code:        purchasingCoupon,
						SubscribeID: purchasingPlanID,
						UserID:      u.UserID,
					}); vErr == nil && vc != nil && vc.Valid {
						planPrice = vc.FinalPrice
					}
				}
				text := fmt.Sprintf(MsgInsufficientBalance, FormatUserBalance(userBal, rate), FormatMoney(planPrice))
				b.clearReplyKeyboardIfGlass(chatID)
				errReply := tgbotapi.NewMessage(chatID, text)
				errReply.ParseMode = tgbotapi.ModeMarkdown
				if b.getMenuMode() == "inline_glass" {
					errReply.ReplyMarkup = InsufficientBalanceInlineKeyboard()
				} else {
					errReply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
				}
				b.sendChattableWithMarkdownFallback(chatID, errReply)
				return
			}

			errMsg := tgbotapi.NewMessage(chatID, FormatBackendError(err))
			errMsg.ParseMode = tgbotapi.ModeMarkdown
			errMsg.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
			b.sendChattableWithMarkdownFallback(chatID, errMsg)
			return
		}

		b.session.Clear(chatID)

		successMsg := tgbotapi.NewMessage(chatID, b.renderSectionMessage("purchase_success", MsgPurchaseSuccess, map[string]string{
			"plan_name": escapeMarkdown(sess.PurchasingPlanName),
		}))
		successMsg.ParseMode = tgbotapi.ModeMarkdown
		successMsg.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
		b.api.Send(successMsg)

		var targetItem *backend.SubscriptionItem
		var fetchErr error

		for attempt := 1; attempt <= 2; attempt++ {
			if attempt > 1 {
				time.Sleep(500 * time.Millisecond)
			}
			subs, err := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 10)
			if err == nil && subs != nil && len(subs.List) > 0 {
				for i, item := range subs.List {
					if item.ID == subResp.UserSubscribeID {
						targetItem = &subs.List[i]
						break
					}
				}
				if targetItem == nil {
					targetItem = &subs.List[0]
				}
				fetchErr = nil
				break
			} else {
				fetchErr = err
			}
		}

		if fetchErr != nil || targetItem == nil {
			log.Printf("Failed to fetch subscription details after purchase for user %d (subID: %d): %v", u.UserID, subResp.UserSubscribeID, fetchErr)
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "purchase_success_fallback"))
			return
		}

		nodes, err := b.client.GetDownloadNodes(ctx, targetItem.ID)
		if err != nil {
			log.Printf("Failed to fetch download nodes for post-purchase sub %d: %v", targetItem.ID, err)
		}
		ps := analyzeDownloadNodes(nodes)

		subLink := b.getSubscribeLink(targetItem.Token)
		statusURL := b.getSubStatusPageURL(targetItem.Token)
		text := BuildSubscriptionDetailTextWithBot(b, targetItem, subLink, getLang(msg.From))

		b.sendSubscriptionMessage(chatID, text, subLink, SubscriptionDetailKeyboardWithProtocols(targetItem.ID, ps, 1, statusURL, subLink))

	case StateAwaitingSubRename:
		newName := strings.TrimSpace(msg.Text)
		if newName == "" || len(newName) > 100 {
			b.sendSimpleMessage(chatID, "⚠️ نام اشتراک باید بین ۱ تا ۱۰۰ کاراکتر باشد. مجدداً وارد کنید:")
			return
		}
		subID := sess.RenameSubID
		page := sess.RenamePage
		if page < 1 {
			page = 1
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		if err := b.client.UpdateUserSubscribe(ctx, &backend.UpdateUserSubscribeRequest{
			UserSubscribeID: subID,
			CustomName:      newName,
		}); err != nil {
			if backend.IsErrorCode(err, 60003) || strings.Contains(err.Error(), "already exists") {
				reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
				reply.ParseMode = tgbotapi.ModeMarkdown
				reply.ReplyMarkup = BackKeyboard()
				b.api.Send(reply)
				return
			}
			b.session.Clear(chatID)
			reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
			reply.ParseMode = tgbotapi.ModeMarkdown
			reply.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
			b.api.Send(reply)
			return
		}

		b.session.Clear(chatID)
		okMsg := tgbotapi.NewMessage(chatID, fmt.Sprintf("✅ نام اشتراک با موفقیت به *%s* تغییر یافت.", escapeMarkdown(newName)))
		okMsg.ParseMode = tgbotapi.ModeMarkdown
		okMsg.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
		b.sendChattableWithMarkdownFallback(chatID, okMsg)

		if subs, sErr := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 100); sErr == nil && subs != nil {
			for i, item := range subs.List {
				if item.ID == subID {
					nodes, _ := b.client.GetDownloadNodes(ctx, item.ID)
					ps := analyzeDownloadNodes(nodes)
					subLink := b.getSubscribeLink(item.Token)
					statusURL := b.getSubStatusPageURL(item.Token)
					text := BuildSubscriptionDetailTextWithBot(b, &subs.List[i], subLink, getLang(msg.From))
					kb := SubscriptionDetailKeyboardWithProtocols(item.ID, ps, page, statusURL, subLink)
					b.sendSubscriptionMessage(chatID, text, subLink, kb)
					return
				}
			}
		}

	case StateAwaitingGatewayAmount:
		amountStr := strings.TrimSpace(msg.Text)
		amount, err := strconv.ParseInt(amountStr, 10, 64)
		if err != nil || amount <= 0 {
			b.sendSimpleMessage(chatID, MsgInvalidAmount)
			return
		}

		maxTopupIRT := b.getMaxTopupIRT()
		if amount > maxTopupIRT {
			b.sendSimpleMessage(chatID, fmt.Sprintf("⚠️ مبلغ وارد شده بیشتر از حداکثر سقف مجاز افزایش موجودی (%s تومان) است. لطفاً مبلغ کمتری وارد کنید.", FormatMoney(maxTopupIRT)))
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		checkoutResp, err := b.client.CreateCustomerCheckout(ctx, &backend.CustomerCheckoutRequest{
			UserID:    u.UserID,
			PaymentID: sess.SelectedPaymentID,
			Amount:    amount,
		})
		if err != nil {
			log.Printf("Failed to create customer checkout: %v", err)
			b.sendSimpleMessage(chatID, MsgGeneralError)
			b.session.Clear(chatID)
			return
		}

		b.session.Clear(chatID)

		text := fmt.Sprintf("✅ *درخواست شارژ حساب ایجاد شد*\n\n💰 مبلغ: *%s تومان*\n💳 روش پرداخت: *%s*\n🧾 شماره سفارش: `%s`\n\nبرای پرداخت، روی دکمه زیر کلیک کنید:\nپس از تکمیل پرداخت، موجودی حساب شما به طور خودکار افزایش خواهد یافت.",
			FormatMoney(amount), sess.SelectedPaymentName, checkoutResp.OrderNo)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonURL("🔗 ورود به درگاه پرداخت", checkoutResp.CheckoutURL),
			),
		)
		reply := tgbotapi.NewMessage(chatID, text)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = keyboard
		b.api.Send(reply)

	case StateAwaitingAmount:
		amountStr := strings.TrimSpace(msg.Text)
		amount, err := strconv.ParseInt(amountStr, 10, 64)
		if err != nil || amount <= 0 {
			b.sendSimpleMessage(chatID, MsgInvalidAmount)
			return
		}

		maxTopupIRT := b.getMaxTopupIRT()
		if amount > maxTopupIRT {
			b.sendSimpleMessage(chatID, fmt.Sprintf("⚠️ مبلغ وارد شده بیشتر از حداکثر سقف مجاز افزایش موجودی (%s تومان) است. لطفاً مبلغ کمتری وارد کنید.", FormatMoney(maxTopupIRT)))
			return
		}

		b.session.SetPendingAmount(chatID, amount)
		b.session.SetState(chatID, StateAwaitingReceipt)

		text := fmt.Sprintf(MsgSendReceipt, FormatMoney(amount))
		reply := tgbotapi.NewMessage(chatID, text)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)

	case StateAwaitingReceipt:
		var fileID string
		isPhoto := false

		if len(msg.Photo) > 0 {
			photo := msg.Photo[len(msg.Photo)-1]
			fileID = photo.FileID
			isPhoto = true
		} else if msg.Document != nil {
			fileID = msg.Document.FileID
		} else {
			b.sendSimpleMessage(chatID, MsgInvalidReceipt)
			return
		}

		base64Receipt, err := b.processReceiptPhoto(fileID)
		if err != nil {
			log.Printf("Failed to process receipt photo: %v", err)
			b.sendSimpleMessage(chatID, MsgGeneralError)
			b.session.Clear(chatID)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		order, err := b.client.CreateRecharge(ctx, &backend.CreateRechargeRequest{
			Tier:           "customer_topup",
			CustomerUserID: u.UserID,
			Amount:         sess.PendingAmount,
			Currency:       "IRT",
			ReceiptType:    "base64",
			ReceiptData:    base64Receipt,
			Source:         "bot",
		})
		if err != nil {
			if backend.IsErrorCode(err, 62002) {
				b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "pending_limit_exceeded"))
				b.session.Clear(chatID)
				return
			}
			log.Printf("Failed to create recharge order on backend: %v", err)
			b.sendSimpleMessage(chatID, FormatBackendError(err))
			b.session.Clear(chatID)
			return
		}

		b.session.Clear(chatID)

		var orderNoLine string
		if order != nil && strings.TrimSpace(order.OrderNo) != "" {
			orderNoLine = fmt.Sprintf("- شماره سفارش: %s\n", escapeMarkdown(order.OrderNo))
		}

		userText := fmt.Sprintf("✅ رسید شما دریافت شد!\n- مبلغ: %s تومان\n%sوضعیت: در انتظار بررسی توسط پشتیبانی\n\nپس از تأیید، موجودی کیف پول شما به‌صورت خودکار افزایش می‌یابد و به شما اطلاع داده می‌شود.",
			escapeMarkdown(FormatMoney(sess.PendingAmount)),
			orderNoLine,
		)

		successMsg := tgbotapi.NewMessage(chatID, userText)
		successMsg.ParseMode = tgbotapi.ModeMarkdown
		successMsg.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
		b.api.Send(successMsg)

		username := msg.From.UserName
		if username == "" {
			username = "NoUsername"
		}
		displayName := msg.From.FirstName
		if msg.From.LastName != "" {
			displayName += " " + msg.From.LastName
		}

		adminText := fmt.Sprintf(MsgAdminNewRequest, escapeMarkdown(username), escapeMarkdown(displayName), chatID, u.UserID, FormatMoney(sess.PendingAmount))
		if order != nil && order.OrderNo != "" {
			adminText += fmt.Sprintf("\n• شماره سفارش: `%s`", order.OrderNo)
		}

		var orderID int64
		if order != nil {
			orderID = order.ID
		}
		allAdminIDs := b.getAllAdminIDs()
		for _, adminID := range allAdminIDs {
			var sendErr error
			if isPhoto {
				adminPhoto := tgbotapi.NewPhoto(adminID, tgbotapi.FileID(fileID))
				adminPhoto.Caption = adminText
				adminPhoto.ParseMode = tgbotapi.ModeMarkdown
				adminPhoto.ReplyMarkup = AdminApprovalKeyboard(orderID)
				_, sendErr = b.api.Send(adminPhoto)
			} else {
				adminDoc := tgbotapi.NewDocument(adminID, tgbotapi.FileID(fileID))
				adminDoc.Caption = adminText
				adminDoc.ParseMode = tgbotapi.ModeMarkdown
				adminDoc.ReplyMarkup = AdminApprovalKeyboard(orderID)
				_, sendErr = b.api.Send(adminDoc)
			}
			if sendErr != nil {
				log.Printf("Failed to send admin notification to %d: %v", adminID, sendErr)
			}
		}

	case StateAdminAwaitingRejectReason:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		reason := strings.TrimSpace(msg.Text)
		if reason == "" {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "reject_reason_required"))
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		err := b.client.ReviewRecharge(ctx, &backend.RechargeReviewRequest{
			ID:     sess.RejectOrderID,
			Action: "reject",
			Reason: reason,
		})

		if err != nil {
			if backend.IsErrorCode(err, 62001) {
				b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "already_reviewed"))
				b.session.Clear(chatID)
				return
			}
			log.Printf("Failed to reject recharge order %d: %v", sess.RejectOrderID, err)
			b.sendSimpleMessage(chatID, MsgGeneralError)
			b.session.Clear(chatID)
			return
		}

		adminUser := msg.From.FirstName
		if msg.From.LastName != "" {
			adminUser += " " + msg.From.LastName
		}
		if msg.From.UserName != "" {
			adminUser += " (@" + msg.From.UserName + ")"
		}

		b.sendSimpleMessage(chatID, fmt.Sprintf("❌ درخواست شارژ رد شد.\nعلت: %s\nتوسط: %s", reason, adminUser))

		// Send customer DM immediately & mark notified in SQLite
		listResp, err := b.client.GetRechargeList(ctx, "customer_topup", "", 1, 100)
		if err == nil && listResp != nil {
			for _, order := range listResp.List {
				if order.ID == sess.RejectOrderID {
					user, err := b.db.GetUserByBackendID(order.CustomerUserID)
					if err == nil && user != nil {
						msgText := Tr(getLang(&tgbotapi.User{ID: user.TelegramID}), "recharge_rejected_user", FormatMoney(order.OriginalAmount), reason)
						b.sendSimpleMessage(user.TelegramID, msgText)
						_ = b.db.SaveRechargeNotified(order.ID, "rejected")
					}
					break
				}
			}
		}

		b.session.Clear(chatID)

	// Admin Settings States
	case StateAdminAwaitingCardNumber:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}

		var digitsOnly strings.Builder
		for _, r := range msg.Text {
			if unicode.IsDigit(r) {
				digitsOnly.WriteRune(r)
			}
		}
		num := digitsOnly.String()
		if len(num) < 13 || len(num) > 19 {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "card_number_invalid"))
			return
		}

		b.session.SetTempCardNumber(chatID, num)
		b.session.SetState(chatID, StateAdminAwaitingCardOwner)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingCardOwner)

	case StateAdminAwaitingCardOwner:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}
		owner := strings.TrimSpace(msg.Text)
		if owner == "" {
			b.sendSimpleMessage(chatID, "⚠️ نام صاحب کارت نمی‌تواند خالی باشد. مجدداً وارد کنید:")
			return
		}

		b.session.SetTempCardOwner(chatID, owner)
		b.session.SetState(chatID, StateAdminAwaitingCardBank)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingCardBank)

	case StateAdminAwaitingCardBank:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}
		bank := strings.TrimSpace(msg.Text)
		b.session.SetTempBankName(chatID, bank)
		b.session.SetState(chatID, StateAdminAwaitingCardInstructions)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingCardInstructions)

	case StateAdminAwaitingCardInstructions:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}
		inst := strings.TrimSpace(msg.Text)
		if inst == "-" {
			inst = ""
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		err := b.client.UpsertPaymentCard(ctx, &backend.PaymentCard{
			CardNumber:   sess.TempCardNumber,
			CardOwner:    sess.TempCardOwner,
			BankName:     sess.TempBankName,
			Enabled:      true,
			Instructions: inst,
		})
		if err != nil {
			log.Printf("UpsertPaymentCard backend error: %v", err)
			var apiErr *backend.APIError
			if errors.As(err, &apiErr) && apiErr.Msg != "" {
				b.sendSimpleMessage(chatID, fmt.Sprintf("⚠️ خطا: %s", apiErr.Msg))
			} else {
				b.sendSimpleMessage(chatID, MsgGeneralError)
			}
			b.session.SetState(chatID, StateAdminAwaitingCardNumber)
			b.sendSimpleMessage(chatID, MsgAdminAwaitingCardNumber)
			return
		}

		reply := tgbotapi.NewMessage(chatID, MsgAdminCardUpdated)
		reply.ReplyMarkup = AdminMenuKeyboard(true)
		b.api.Send(reply)
		b.session.Clear(chatID)

	case StateAdminAwaitingStaffAdd:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}

		var targetID int64
		var targetName string

		if msg.ForwardFrom != nil {
			targetID = msg.ForwardFrom.ID
			targetName = msg.ForwardFrom.FirstName
			if msg.ForwardFrom.LastName != "" {
				targetName += " " + msg.ForwardFrom.LastName
			}
			if msg.ForwardFrom.UserName != "" {
				targetName += " (@" + msg.ForwardFrom.UserName + ")"
			}
		} else {
			txt := strings.TrimSpace(msg.Text)
			parsedID, err := strconv.ParseInt(txt, 10, 64)
			if err != nil || parsedID <= 0 {
				b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_invalid_id"))
				return
			}
			targetID = parsedID
			targetName = fmt.Sprintf("Staff_%d", targetID)
		}

		if err := b.db.AddStaff(targetID, targetName); err != nil {
			log.Printf("Failed to add staff: %v", err)
			b.sendSimpleMessage(chatID, MsgGeneralError)
		} else {
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "staff_added_success"))
			b.syncStaffToBackend()
		}
		b.session.Clear(chatID)

	case StateAdminAwaitingChannel:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}

		input := strings.TrimSpace(msg.Text)
		if strings.EqualFold(input, "off") || input == "0" || input == "none" {
			_ = b.db.SetSetting("required_channel", "")
			emptyChan := ""
			b.pushBotConfigToBackend(&backend.BotConfigUpdate{RequiredChannel: &emptyChan})
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "channel_cleared_success"))
			b.session.Clear(chatID)
			return
		}

		if !strings.HasPrefix(input, "@") {
			input = "@" + input
		}

		chatMemberConfig := tgbotapi.GetChatMemberConfig{
			ChatConfigWithUser: tgbotapi.ChatConfigWithUser{
				SuperGroupUsername: input,
				UserID:             b.api.Self.ID,
			},
		}
		member, err := b.api.GetChatMember(chatMemberConfig)
		if err != nil || (member.Status != "administrator" && member.Status != "creator") {
			log.Printf("Warning: bot is not admin in channel %s: %v", input, err)
			b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "channel_warning_not_admin", input))
		}

		_ = b.db.SetSetting("required_channel", input)
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{RequiredChannel: &input})
		b.sendSimpleMessage(chatID, Tr(getLang(msg.From), "channel_updated_success"))
		b.session.Clear(chatID)

	case StateAwaitingCouponCode:
		code := strings.TrimSpace(msg.Text)
		if code == "" {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً کد تخفیف را وارد کنید:")
			return
		}
		planID := sess.PurchasingPlanID
		tag := sess.PurchasingPlanTag
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var uid int64
		if u != nil {
			uid = u.UserID
		}
		valResp, err := b.client.ValidateCoupon(ctx, &backend.ValidateCouponRequest{
			Code:        code,
			SubscribeID: planID,
			UserID:      uid,
		})
		if err != nil || valResp == nil || !valResp.Valid {
			b.sendSimpleMessage(chatID, "❌ کد تخفیف نامعتبر، منقضی یا غیرقابل استفاده برای این پلان است. مجدداً تلاش کنید یا دکمه بازگشت را بزنید:")
			return
		}
		b.session.SetPurchasingCoupon(chatID, valResp.Code)
		b.session.SetState(chatID, StateNone)

		okMsg := tgbotapi.NewMessage(chatID, fmt.Sprintf("🎟️ *کد تخفیف `%s` اعمال شد!*\n\n• مبلغ اولیه: %s تومان\n• تخفیف: -%s تومان\n• مبلغ نهایی: *%s تومان*",
			escapeMarkdown(valResp.Code),
			FormatMoney(valResp.OriginalPrice),
			FormatMoney(valResp.DiscountAmount),
			FormatMoney(valResp.FinalPrice),
		))
		okMsg.ParseMode = tgbotapi.ModeMarkdown
		okMsg.ReplyMarkup = b.getEffectiveMainReplyMarkup(isAdmin)
		b.sendChattableWithMarkdownFallback(chatID, okMsg)

		confirmMsg := tgbotapi.NewMessage(chatID, "برای ادامه خرید روی دکمه زیر کلیک کنید:")
		confirmMsg.ReplyMarkup = PurchaseConfirmKeyboard(planID, tag)
		b.api.Send(confirmMsg)
		return

	case StateAdminAwaitingCouponCode:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		code := strings.ToUpper(strings.TrimSpace(msg.Text))
		if code == "-" {
			code = ""
		}
		b.session.SetTempCouponCode(chatID, code)
		b.session.SetState(chatID, StateAdminAwaitingCouponType)
		b.sendSimpleMessage(chatID, "📊 نوع تخفیف را وارد کنید:\n• عدد `1` برای تخفیف درصدی (٪)\n• عدد `2` برای تخفیف مبلغ ثابت (تومان)")
		return

	case StateAdminAwaitingCouponType:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		tVal := strings.TrimSpace(msg.Text)
		if tVal != "1" && tVal != "2" {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً فقط `1` (درصدی) یا `2` (مبلغ ثابت) وارد کنید:")
			return
		}
		cType := uint8(1)
		prompt := "💯 درصد تخفیف را وارد کنید (۱ تا ۱۰۰):"
		if tVal == "2" {
			cType = 2
			prompt = "💰 مبلغ تخفیف را به تومان وارد کنید (مثلاً: 15000):"
		}
		b.session.SetTempCouponType(chatID, cType)
		b.session.SetState(chatID, StateAdminAwaitingCouponDiscount)
		b.sendSimpleMessage(chatID, prompt)
		return

	case StateAdminAwaitingCouponDiscount:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		disc, err := strconv.ParseInt(strings.TrimSpace(msg.Text), 10, 64)
		if err != nil || disc <= 0 || (sess.TempCouponType == 1 && disc > 100) {
			b.sendSimpleMessage(chatID, "⚠️ مقدار تخفیف نامعتبر است. مجدداً وارد کنید:")
			return
		}
		b.session.SetTempCouponDiscount(chatID, disc)
		b.session.SetState(chatID, StateAdminAwaitingCouponLimit)
		b.sendSimpleMessage(chatID, "🔢 حداکثر تعداد دفعات مجاز استفاده را وارد کنید (`0` برای نامحدود):")
		return

	case StateAdminAwaitingCouponLimit:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		limitVal, err := strconv.ParseInt(strings.TrimSpace(msg.Text), 10, 64)
		if err != nil || limitVal < 0 {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً یک عدد صحیح غیرمنفی وارد کنید (`0` برای نامحدود):")
			return
		}
		code := sess.TempCouponCode
		cType := sess.TempCouponType
		disc := sess.TempCouponDiscount
		b.session.Clear(chatID)
		name := code
		if name == "" {
			name = "Bot Coupon"
		}
		enableTrue := true
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.client.CreateResellerCoupon(ctx, &backend.CreateResellerCouponRequest{
			Name:      name,
			Code:      code,
			Count:     limitVal,
			Type:      cType,
			Discount:  disc,
			UserLimit: 1,
			Enable:    &enableTrue,
		}); err != nil {
			errMsg := tgbotapi.NewMessage(chatID, FormatBackendError(err))
			errMsg.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
			b.api.Send(errMsg)
			return
		}
		okMsg := tgbotapi.NewMessage(chatID, "✅ کد تخفیف با موفقیت ایجاد شد!")
		okMsg.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
		b.api.Send(okMsg)
		return

	case StateAdminAwaitingPlanSubscribeID:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		subIDStr := strings.TrimSpace(msg.Text)
		subID, err := strconv.Atoi(subIDStr)
		if err != nil || subID <= 0 {
			b.sendSimpleMessage(chatID, MsgAdminInvalidSubscribeID)
			return
		}

		b.session.SetTempPlanSubscribeID(chatID, subID)
		b.session.SetState(chatID, StateAdminAwaitingPlanName)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingPlanName)

	case StateAdminAwaitingPlanName:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		name := strings.TrimSpace(msg.Text)
		if name == "" {
			b.sendSimpleMessage(chatID, "⚠️ نام پلان نمی‌تواند خالی باشد. مجدداً وارد کنید:")
			return
		}

		b.session.SetTempPlanName(chatID, name)
		b.session.SetState(chatID, StateAdminAwaitingPlanTrafficGB)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingPlanTrafficGB)

	case StateAdminAwaitingPlanTrafficGB:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		gbVal, err := strconv.ParseFloat(strings.TrimSpace(msg.Text), 64)
		if err != nil || gbVal <= 0 {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً یک عدد معتبر بزرگتر از صفر (حجم به گیگابایت) وارد کنید:")
			return
		}
		bytes := int64(gbVal * 1024 * 1024 * 1024)
		b.session.SetTempPlanTrafficAndDuration(chatID, bytes, "", -1)
		b.session.SetState(chatID, StateAdminAwaitingPlanDuration)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingPlanDuration)

	case StateAdminAwaitingPlanDuration:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		unit := strings.TrimSpace(msg.Text)
		if unit == "" {
			unit = "month"
		}
		b.session.SetTempPlanTrafficAndDuration(chatID, 0, unit, -1)
		b.session.SetState(chatID, StateAdminAwaitingPlanDeviceLimit)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingPlanDeviceLimit)

	case StateAdminAwaitingPlanDeviceLimit:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		devLimit, err := strconv.ParseInt(strings.TrimSpace(msg.Text), 10, 64)
		if err != nil || devLimit < 0 {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً عدد صحیح (0 برای نامحدود) وارد کنید:")
			return
		}
		b.session.SetTempPlanTrafficAndDuration(chatID, 0, "", devLimit)
		b.session.SetState(chatID, StateAdminAwaitingPlanPrice)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingPlanPrice)

	case StateAdminAwaitingPlanPrice:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		priceStr := strings.TrimSpace(msg.Text)
		price, err := strconv.ParseInt(priceStr, 10, 64)
		if err != nil || price <= 0 {
			b.sendSimpleMessage(chatID, MsgAdminInvalidPrice)
			return
		}

		b.session.SetTempPlanPrice(chatID, price)
		b.session.SetState(chatID, StateAdminAwaitingPlanDescription)
		b.sendSimpleMessage(chatID, MsgAdminAwaitingPlanDescription)

	case StateAdminAwaitingPlanDescription:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		desc := strings.TrimSpace(msg.Text)
		if desc == "-" {
			desc = ""
		}

		trafficBytes := sess.TempPlanTrafficBytes
		if trafficBytes <= 0 {
			trafficBytes = 10 * 1024 * 1024 * 1024
		}
		unitTime := sess.TempPlanUnitTime
		if unitTime == "" {
			unitTime = "month"
		}

		req := &backend.CreateResellerSubscribeRequest{
			Name:                   sess.TempPlanName,
			UnitPrice:              sess.TempPlanPrice,
			Description:            desc,
			ResellerSubscriptionID: int64(sess.TempPlanSubscribeID),
			BotID:                  b.cfg.BotID,
			UnitTime:               unitTime,
			Traffic:                trafficBytes,
			DeviceLimit:            sess.TempPlanDeviceLimit,
			Show:                   true,
			Sell:                   true,
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		err := b.client.CreateResellerSubscribe(ctx, req)
		if err != nil {
			log.Printf("Failed to save new plan to backend: %v", err)
			b.sendSimpleMessage(chatID, FormatBackendError(err))
		} else {
			b.sendSimpleMessage(chatID, MsgAdminPlanAdded)
		}

		b.session.Clear(chatID)

		// List updated plans
		apiResp, _ := b.client.GetResellerSubscribeList(ctx, 1, 100)
		reply := tgbotapi.NewMessage(chatID, MsgAdminPlansList)
		reply.ParseMode = tgbotapi.ModeMarkdown
		if apiResp != nil {
			var filtered []backend.ResellerSubscribePlan
			for _, p := range apiResp.List {
				if b.cfg.BotID > 0 && p.BotID > 0 && p.BotID != b.cfg.BotID {
					continue
				}
				filtered = append(filtered, p)
			}
			reply.ReplyMarkup = AdminPlansInlineKeyboard(filtered)
		}
		b.api.Send(reply)

	case StateAdminAwaitingUserLookup:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		query := strings.TrimSpace(msg.Text)
		if query == "" {
			b.sendSimpleMessage(chatID, "⚠️ مقدار جستجو نمی‌تواند خالی باشد:")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var targetUserID int64
		if parsedID, pErr := strconv.ParseInt(query, 10, 64); pErr == nil && parsedID > 0 {
			// Check local SQLite first by Telegram ID or backend User ID (never call RegisterUser so we don't auto-create)
			if localU, _ := b.db.GetUser(parsedID); localU != nil {
				targetUserID = localU.UserID
			} else if localByID, _ := b.db.GetUserByBackendID(parsedID); localByID != nil {
				targetUserID = localByID.UserID
			}
		}

		subsResp, sErr := b.client.GetAllUserSubscriptions(ctx, 1, 10, query, 0)
		if targetUserID == 0 && sErr == nil && subsResp != nil && len(subsResp.List) > 0 {
			targetUserID = subsResp.List[0].UserID
		}
		if targetUserID == 0 {
			if parsedID, pErr := strconv.ParseInt(query, 10, 64); pErr == nil && parsedID > 0 {
				targetUserID = parsedID
			} else {
				b.sendSimpleMessage(chatID, "⚠️ کاربری با این مشخصات یافت نشد.")
				return
			}
		}
		userSubs, _ := b.client.GetUserSubscriptions(ctx, targetUserID, 1, 10)

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("👤 *اطلاعات کاربر `#%d`*\n", targetUserID))
		if userSubs != nil {
			sb.WriteString(fmt.Sprintf("• تعداد اشتراک‌ها: *%d*\n", userSubs.Total))
			for _, sub := range userSubs.List {
				used := sub.Download + sub.Upload
				sb.WriteString(fmt.Sprintf("  - `%s` (%s / %s)\n", escapeMarkdown(sub.GetName()), FormatTraffic(used), FormatTraffic(sub.Traffic)))
			}
		}
		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, sb.String())
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminUserActionsKeyboard(targetUserID, true)
		b.sendChattableWithMarkdownFallback(chatID, reply)

	case StateAdminAwaitingUserCreditAmount:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		amount, err := strconv.ParseInt(strings.TrimSpace(msg.Text), 10, 64)
		if err != nil || amount == 0 {
			b.sendSimpleMessage(chatID, "⚠️ لطفاً یک عدد غیرصفر (به تومان) وارد کنید:")
			return
		}
		targetUID := sess.TargetUserID
		b.session.Clear(chatID)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.client.UpdateUserBalance(ctx, &backend.BalanceUpdateRequest{
			UserID: targetUID,
			Amount: amount,
			Reason: "Admin adjustment via Telegram bot",
		}); err != nil {
			b.sendSimpleMessage(chatID, FormatBackendError(err))
			return
		}
		reply := tgbotapi.NewMessage(chatID, fmt.Sprintf("✅ موجودی کاربر `#%d` به مقدار `%s تومان` با موفقیت بروزرسانی شد.", targetUID, FormatMoney(amount)))
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
		b.api.Send(reply)

	case StateAdminAwaitingBroadcast:
		if !b.isOwner(chatID) {
			b.session.Clear(chatID)
			return
		}
		txt := strings.TrimSpace(msg.Text)
		if txt == "" {
			b.sendSimpleMessage(chatID, "⚠️ متن پیام نمی‌تواند خالی باشد:")
			return
		}
		b.session.SetBroadcastText(chatID, txt)
		b.session.SetState(chatID, StateNone)
		users, _ := b.db.GetAllUsers()
		preview := fmt.Sprintf("📢 *پیش‌نمایش پیام همگانی* (ارسال به %d کاربر):\n\n%s", len(users), txt)
		reply := tgbotapi.NewMessage(chatID, preview)
		reply.ReplyMarkup = AdminBroadcastConfirmKeyboard()
		b.api.Send(reply)

	case StateAdminAwaitingWelcomeText:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		txt := strings.TrimSpace(msg.Text)
		if txt == "" {
			txt = strings.TrimSpace(msg.Caption)
		}
		if txt == "" {
			b.sendSimpleMessage(chatID, "⚠️ متن پیام خوش‌آمدگویی نمی‌تواند خالی باشد. مجدداً وارد کنید:")
			return
		}

		_ = b.db.SetSetting("welcome_text", txt)
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{WelcomeText: &txt})

		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminWelcomeTextUpdated)
		reply.ReplyMarkup = AdminWelcomeSettingsKeyboard()
		b.api.Send(reply)

	case StateAdminAwaitingWelcomeImage:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		if len(msg.Photo) == 0 {
			b.sendSimpleMessage(chatID, "⚠️ خطا! لطفاً تصویر جدید پیام خوش‌آمدگویی را ارسال نمایید:")
			return
		}

		photo := msg.Photo[len(msg.Photo)-1]
		_ = b.db.SetSetting("welcome_image", photo.FileID)
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{WelcomeImage: &photo.FileID})

		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminWelcomeImgUpdated)
		reply.ReplyMarkup = AdminWelcomeSettingsKeyboard()
		b.api.Send(reply)

	case StateAdminAwaitingSupportText:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		txt := strings.TrimSpace(msg.Text)
		if txt == "" {
			b.sendSimpleMessage(chatID, "⚠️ متن پیام پشتیبانی نمی‌تواند خالی باشد. مجدداً وارد کنید:")
			return
		}

		_ = b.db.SetSetting("support_text", txt)
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{SupportText: &txt})

		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminSupportTextUpdated)
		reply.ReplyMarkup = AdminSupportSettingsKeyboard()
		b.api.Send(reply)

	case StateAdminAwaitingSupportImage:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		if len(msg.Photo) == 0 {
			b.sendSimpleMessage(chatID, "⚠️ خطا! لطفاً تصویر جدید برای پیام پشتیبانی را ارسال نمایید:")
			return
		}

		photo := msg.Photo[len(msg.Photo)-1]
		_ = b.db.SetSetting("support_image", photo.FileID)
		b.pushBotConfigToBackend(&backend.BotConfigUpdate{SupportImage: &photo.FileID})

		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminSupportImgUpdated)
		reply.ReplyMarkup = AdminSupportSettingsKeyboard()
		b.api.Send(reply)

	case StateAdminAwaitingTagDisplayName:
		if !isAdmin {
			b.session.Clear(chatID)
			return
		}
		newName := strings.TrimSpace(msg.Text)
		if newName == "" {
			b.sendSimpleMessage(chatID, "⚠️ نام نمایشی دسته نمی‌تواند خالی باشد. مجدداً وارد کنید:")
			return
		}

		err := b.db.SetTagMapping(sess.TempPlanName, newName) // TempPlanName stores original tag name
		if err != nil {
			log.Printf("Failed to save tag mapping: %v", err)
			b.sendSimpleMessage(chatID, MsgGeneralError)
		} else {
			b.sendSimpleMessage(chatID, "✅ نام نمایشی با موفقیت ذخیره شد.")
			if allTags, err := b.db.GetAllTagMappings(); err == nil {
				b.pushBotConfigToBackend(&backend.BotConfigUpdate{TagMappings: allTags})
			}
		}

		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminPanelWelcome)
		reply.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
		b.api.Send(reply)

	default:
		log.Printf("Clearing unknown/stale state %q for chat %d", sess.State, chatID)
		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, "لطفاً یک گزینه از منو را انتخاب کنید:")
		if b.getMenuMode() == "inline_glass" {
			b.clearReplyKeyboardIfGlass(chatID)
			reply.ReplyMarkup = b.getMainMenuInlineKeyboard(isAdmin)
		} else {
			reply.ReplyMarkup = b.getMainMenuKeyboard(isAdmin)
		}
		b.api.Send(reply)
	}
}

func (b *Bot) sendSimpleMessage(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	b.api.Send(msg)
}

func (b *Bot) renderSubscriptionsListPage(chatID int64, messageID int, page int, from *tgbotapi.User) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const pageSize = 8
	if page < 1 {
		page = 1
	}

	u, err := b.db.GetUser(chatID)
	if err != nil || u == nil {
		b.sendSimpleMessage(chatID, MsgGeneralError)
		return
	}

	if b.cfg != nil && b.cfg.BotID > 0 {
		syncCtx, syncCancel := context.WithTimeout(context.Background(), 5*time.Second)
		syncResp, syncErr := b.client.RegisterUser(syncCtx, &backend.UserRegisterRequest{TelegramID: chatID})
		syncCancel()
		if syncErr == nil && syncResp != nil && syncResp.UserID > 0 && syncResp.UserID != u.UserID {
			u.UserID = syncResp.UserID
			_ = b.db.SaveUser(u)
		}
	}

	resp, err := b.client.GetUserSubscriptions(ctx, u.UserID, page, pageSize)
	if err != nil {
		log.Printf("Failed to get user subscriptions for %d (page %d): %v", u.UserID, page, err)
		msg := tgbotapi.NewMessage(chatID, FormatBackendError(err))
		msg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(msg)
		return
	}

	lang := getLang(from)

	if resp == nil || resp.Total == 0 || len(resp.List) == 0 {
		text := Tr(lang, "no_subscriptions_text")
		kb := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData(Tr(lang, "buy_service_btn"), "cb_buy_service"),
			),
		)

		if messageID > 0 {
			editMsg := tgbotapi.NewEditMessageText(chatID, messageID, text)
			editMsg.ParseMode = tgbotapi.ModeMarkdown
			editMsg.ReplyMarkup = &kb
			b.api.Send(editMsg)
		} else {
			msg := tgbotapi.NewMessage(chatID, text)
			msg.ParseMode = tgbotapi.ModeMarkdown
			msg.ReplyMarkup = kb
			b.api.Send(msg)
		}
		return
	}

	totalPages := (resp.Total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
	}

	text := fmt.Sprintf(Tr(lang, "subscriptions_list_title"), resp.Total)
	kb := SubscriptionsListKeyboard(resp.List, page, totalPages, lang)

	if messageID > 0 {
		b.editMessageTextWithCustomMarkup(chatID, messageID, text, tgbotapi.ModeMarkdown, kb)
	} else {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = kb
		b.api.Send(msg)
	}
}

func (b *Bot) handleBuyService(chatID int64) {
	if !b.checkChannelGate(chatID) {
		return
	}
	b.renderTagsMenu(chatID, 0)
}

func (b *Bot) renderTagsMenu(chatID int64, messageID int) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
	if err != nil {
		log.Printf("Failed to get plans from backend: %v", err)
		if backend.IsErrorCode(err, 60002) || strings.Contains(err.Error(), "60002") || strings.Contains(err.Error(), "SubscribeNotAvailable") {
			msg := tgbotapi.NewMessage(chatID, MsgNoResellerSubscriptionError)
			msg.ParseMode = tgbotapi.ModeMarkdown
			b.api.Send(msg)
		} else {
			b.sendSimpleMessage(chatID, MsgGeneralError)
		}
		return
	}

	tagMap := make(map[string]bool)
	var plans []backend.ResellerSubscribePlan
	for _, p := range apiResp.List {
		if p.Show {
			if b.cfg.BotID > 0 && p.BotID > 0 && p.BotID != b.cfg.BotID {
				continue
			}
			plans = append(plans, p)
			for _, t := range p.NodeTags {
				tag := strings.TrimSpace(t)
				if tag != "" {
					tagMap[tag] = true
				}
			}
		}
	}

	if len(plans) == 0 {
		msg := tgbotapi.NewMessage(chatID, MsgNoPlansAvailable)
		msg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(msg)
		return
	}

	var uniqueTags []string
	for tag := range tagMap {
		uniqueTags = append(uniqueTags, tag)
	}

	var tagItems []TagItem
	for _, tag := range uniqueTags {
		disp, err := b.db.GetTagMapping(tag)
		if err != nil || disp == "" {
			disp = tag
		}
		tagItems = append(tagItems, TagItem{
			Original: tag,
			Display:  disp,
		})
	}

	if len(tagItems) > 1 {
		text := "🏷️ لطفاً دسته مورد نظر خود را انتخاب کنید:"
		kb := TagsInlineKeyboard(tagItems)
		if messageID > 0 {
			b.editMessageTextWithCustomMarkup(chatID, messageID, text, tgbotapi.ModeMarkdown, kb)
		} else {
			msg := tgbotapi.NewMessage(chatID, text)
			msg.ParseMode = tgbotapi.ModeMarkdown
			msg.ReplyMarkup = kb
			b.sendChattableWithMarkdownFallback(chatID, msg)
		}
		return
	}

	text := MsgPlansList
	kb := PlansInlineKeyboard(plans, "")
	if messageID > 0 {
		b.editMessageTextWithCustomMarkup(chatID, messageID, text, tgbotapi.ModeMarkdown, kb)
	} else {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = kb
		b.sendChattableWithMarkdownFallback(chatID, msg)
	}
}

func getUserBalance(resp *backend.UserRegisterResponse) int64 {
	if resp == nil {
		return 0
	}
	if resp.ResellerBalance > 0 || resp.Balance == 0 {
		return resp.ResellerBalance
	}
	return resp.Balance
}
