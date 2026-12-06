package bot

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"reseller-bot/pkg/backend"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (b *Bot) handleCallbackQuery(cb *tgbotapi.CallbackQuery) {
	if cb == nil || cb.From == nil {
		return
	}
	var chatID int64
	var messageID int
	if cb.Message != nil {
		chatID = cb.Message.Chat.ID
		messageID = cb.Message.MessageID
	} else {
		chatID = cb.From.ID
	}
	data := cb.Data
	log.Printf("Received callback query from %d: %s", chatID, data)

	// Check if user is admin
	isAdmin := b.isAdmin(chatID)

	// Clear any lingering text-input state when user clicks a navigation/menu/flow callback
	if data == "cb_buy_service" || data == "cb_topup_balance" || data == "cb_main_menu" ||
		data == "back_to_tags" || data == "plan_cancel" ||
		strings.HasPrefix(data, "menu_btn_") || strings.HasPrefix(data, "select_tag_") ||
		strings.HasPrefix(data, "plan_detail_") || strings.HasPrefix(data, "plan_buy_") ||
		strings.HasPrefix(data, "subs_page_") || strings.HasPrefix(data, "sub_detail_") ||
		strings.HasPrefix(data, "topup_c2c_") || strings.HasPrefix(data, "topup_gw_") {
		b.session.SetState(chatID, StateNone)
	}

	// Channel Gate Recheck
	if data == "check_channel_join" {
		if b.checkChannelGate(chatID) {
			b.answerCallback(cb.ID, "✅ عضویت شما تایید شد!", false)
			b.sendSimpleMessage(chatID, "✅ عضویت شما تایید شد. اکنون می‌توانید از ربات استفاده کنید.")
		} else {
			b.answerCallback(cb.ID, "⚠️ هنوز در کانال عضو نشده‌اید.", true)
		}
		return
	}

	if data == "subs_noop" {
		b.answerCallback(cb.ID, "", false)
		return
	}

	if data == "menu_admin_panel" {
		if !isAdmin {
			b.answerCallback(cb.ID, "⚠️ شما دسترسی به این بخش را ندارید.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		b.session.Clear(chatID)
		reply := tgbotapi.NewMessage(chatID, MsgAdminPanelWelcome)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = AdminMenuKeyboard(b.isOwner(chatID))
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "menu_btn_") {
		parts := strings.Split(data, "_") // menu_btn_<row>_<col>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "", false)
			return
		}
		rIdx, errR := strconv.Atoi(parts[2])
		cIdx, errC := strconv.Atoi(parts[3])
		layout := b.getEffectiveLayoutForActions()
		if errR != nil || errC != nil || rIdx < 0 || rIdx >= len(layout) || cIdx < 0 || cIdx >= len(layout[rIdx]) {
			b.answerCallback(cb.ID, "دکمه منقضی شده است؛ لطفاً /start را ارسال کنید.", true)
			return
		}
		btn := layout[rIdx][cIdx]
		b.answerCallback(cb.ID, "", false)
		u, _ := b.db.GetUser(chatID)
		b.executeMenuAction(chatID, u, cb.From, isAdmin, btn.Action, btn.Text, btn.URL, btn.Style, btn.Label)
		return
	}

	if data == "back_to_tags" {
		b.answerCallback(cb.ID, "", false)
		b.renderTagsMenu(chatID, messageID)
		return
	}

	if data == "cb_buy_service" {
		b.answerCallback(cb.ID, "", false)
		b.handleBuyService(chatID)
		return
	}

	if data == "cb_topup_balance" {
		b.answerCallback(cb.ID, "", false)
		if b.checkChannelGate(chatID) {
			b.handleTopUp(chatID, cb.From)
		}
		return
	}

	if data == "cb_main_menu" {
		b.answerCallback(cb.ID, "", false)
		b.session.Clear(chatID)
		name := cb.From.FirstName
		if name == "" {
			name = "Co Worker"
		} else if cb.From.LastName != "" {
			name += " " + cb.From.LastName
		}
		welcomeText, _ := b.db.GetSetting("welcome_text")
		welcomeText = formatWelcomeMessage(welcomeText, name)
		welcomeImage, _ := b.db.GetSetting("welcome_image")
		b.sendWelcomeMenu(chatID, isAdmin, welcomeText, welcomeImage)
		return
	}

	if strings.HasPrefix(data, "subs_page_") {
		pageStr := strings.TrimPrefix(data, "subs_page_")
		page, _ := strconv.Atoi(pageStr)
		b.answerCallback(cb.ID, "", false)
		b.renderSubscriptionsListPage(chatID, cb.Message.MessageID, page, cb.From)
		return
	}

	if strings.HasPrefix(data, "topup_c2c_") {
		b.answerCallback(cb.ID, "", false)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		card, err := b.client.GetPaymentCard(ctx, b.cfg.BotID)
		if err != nil || card == nil || !card.Enabled || strings.TrimSpace(card.CardNumber) == "" {
			b.sendSimpleMessage(chatID, Tr(getLang(cb.From), "payments_unavailable"))
			return
		}

		text := fmt.Sprintf(MsgTopUpCardInfo, card.CardNumber, card.CardOwner)
		reply := tgbotapi.NewMessage(chatID, text)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		b.session.SetState(chatID, StateAwaitingAmount)
		return
	}

	if strings.HasPrefix(data, "topup_gw_") {
		b.answerCallback(cb.ID, "", false)
		idStr := strings.TrimPrefix(data, "topup_gw_")
		paymentID, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			b.sendSimpleMessage(chatID, MsgGeneralError)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		methods, err := b.client.GetPaymentMethods(ctx)
		var targetMethod *backend.PaymentMethodItem
		if err == nil {
			for _, m := range methods {
				if m.ID == paymentID && m.Enable {
					targetMethod = &m
					break
				}
			}
		}

		if targetMethod == nil {
			b.sendSimpleMessage(chatID, Tr(getLang(cb.From), "payments_unavailable"))
			return
		}

		name := targetMethod.Name
		if name == "" {
			name = targetMethod.Platform
		}

		b.session.SetSelectedPayment(chatID, targetMethod.ID, name, targetMethod.Platform)
		b.session.SetState(chatID, StateAwaitingGatewayAmount)

		text := fmt.Sprintf("💳 پرداخت آنلاین از طریق *%s*\n\nلطفاً مبلغ مورد نظر برای افزایش موجودی را به تومان وارد کنید:\n(مثلاً: 50000)", name)
		reply := tgbotapi.NewMessage(chatID, text)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "sub_detail_") {
		parts := strings.Split(data, "_") // sub_detail_<id> or sub_detail_<id>_<page>
		if len(parts) < 3 {
			b.answerCallback(cb.ID, "اشتراک نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "اشتراک نامعتبر است.", true)
			return
		}
		page := 1
		if len(parts) >= 4 {
			if p, err := strconv.Atoi(parts[3]); err == nil && p > 0 {
				page = p
			}
		}
		b.answerCallback(cb.ID, "", false)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		u, err := b.db.GetUser(chatID)
		if err != nil || u == nil {
			b.sendSimpleMessage(chatID, MsgGeneralError)
			return
		}

		var targetItem *backend.SubscriptionItem
		subs, err := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 100)
		if err == nil && subs != nil {
			for i, item := range subs.List {
				if item.ID == subID {
					targetItem = &subs.List[i]
					break
				}
			}
		}

		if targetItem == nil {
			b.sendSimpleMessage(chatID, "اشتراک یافت نشد.")
			return
		}

		nodes, err := b.client.GetDownloadNodes(ctx, targetItem.ID)
		if err != nil {
			log.Printf("Failed to fetch download nodes for sub %d: %v", targetItem.ID, err)
		}
		ps := analyzeDownloadNodes(nodes)

		subLink := b.getSubscribeLink(targetItem.Token)
		statusURL := b.getSubStatusPageURL(targetItem.Token)
		text := BuildSubscriptionDetailTextWithBot(b, targetItem, subLink, getLang(cb.From))

		kb := SubscriptionDetailKeyboardWithProtocols(targetItem.ID, ps, page, statusURL, subLink)
		b.sendSubscriptionMessage(chatID, text, subLink, kb)
		return
	}

	if strings.HasPrefix(data, "sub_renew_confirm_") {
		parts := strings.Split(data, "_") // sub_renew_confirm_<id>_<page>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		kb := SubscriptionActionConfirmKeyboard("sub_renew", subID, page)
		msg := tgbotapi.NewMessage(chatID, "🔄 *تایید تمدید اشتراک*\n\nآیا می‌خواهید این اشتراک را با کسر هزینه از کیف پول تمدید کنید؟\n(حجم و تاریخ انقضای سرویس طبق پلان شما تمدید می‌شود.)")
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = kb
		b.api.Send(msg)
		return
	}

	if strings.HasPrefix(data, "sub_renew_exec_") {
		if !b.session.TryLock(chatID) {
			b.answerCallback(cb.ID, "درخواست شما در حال پردازش است...", true)
			return
		}
		defer b.session.Unlock(chatID)

		parts := strings.Split(data, "_") // sub_renew_exec_<id>_<page>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		renewResp, err := b.client.RenewUserSubscribe(ctx, &backend.RenewUserSubscribeRequest{
			UserSubscribeID:   subID,
			ChargeFromBalance: true,
		})
		if err != nil {
			b.answerCallback(cb.ID, "❌ خطا در تمدید اشتراک", true)
			reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
			reply.ParseMode = tgbotapi.ModeMarkdown
			b.api.Send(reply)
			return
		}

		b.answerCallback(cb.ID, "✅ تمدید با موفقیت انجام شد!", false)
		u, _ := b.db.GetUser(chatID)
		if u != nil {
			if subs, sErr := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 100); sErr == nil && subs != nil {
				for i, item := range subs.List {
					if item.ID == renewResp.UserSubscribeID {
						nodes, _ := b.client.GetDownloadNodes(ctx, item.ID)
						ps := analyzeDownloadNodes(nodes)
						subLink := b.getSubscribeLink(item.Token)
						statusURL := b.getSubStatusPageURL(item.Token)
						text := "✅ *تمدید اشتراک با موفقیت انجام شد!*\n\n" + BuildSubscriptionDetailTextWithBot(b, &subs.List[i], subLink, getLang(cb.From))
						kb := SubscriptionDetailKeyboardWithProtocols(item.ID, ps, page, statusURL, subLink)
						b.sendSubscriptionMessage(chatID, text, subLink, kb)
						return
					}
				}
			}
		}
		b.sendSimpleMessage(chatID, "✅ اشتراک شما با موفقیت تمدید شد.")
		return
	}

	if strings.HasPrefix(data, "sub_reset_confirm_") {
		parts := strings.Split(data, "_") // sub_reset_confirm_<id>_<page>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		kb := SubscriptionActionConfirmKeyboard("sub_reset", subID, page)
		msg := tgbotapi.NewMessage(chatID, "🔑 *تایید تغییر لینک اشتراک*\n\nبا تغییر لینک، لینک و کلیدهای قبلی بلافاصله غیرفعال می‌شوند و باید لینک جدید را در برنامه خود وارد کنید.\nآیا مطمئن هستید؟")
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = kb
		b.api.Send(msg)
		return
	}

	if strings.HasPrefix(data, "sub_reset_exec_") {
		if !b.session.TryLock(chatID) {
			b.answerCallback(cb.ID, "درخواست شما در حال پردازش است...", true)
			return
		}
		defer b.session.Unlock(chatID)

		parts := strings.Split(data, "_") // sub_reset_exec_<id>_<page>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		resetResp, err := b.client.ResetUserSubscribeToken(ctx, subID)
		if err != nil {
			b.answerCallback(cb.ID, "❌ خطا در تغییر لینک", true)
			reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
			reply.ParseMode = tgbotapi.ModeMarkdown
			b.api.Send(reply)
			return
		}

		b.answerCallback(cb.ID, "✅ لینک جدید ساخته شد!", false)
		newLink := b.getSubscribeLink(resetResp.Token)
		statusURL := b.getSubStatusPageURL(resetResp.Token)
		kb := SubscriptionDetailKeyboardWithActions(subID, false, false, page, statusURL, newLink)
		txt := fmt.Sprintf("🔑 *لینک اشتراک جدید با موفقیت ساخته شد!*\n\nلینک قبلی غیرفعال گردید. لینک جدید:\n```\n%s\n```", newLink)
		b.sendSubscriptionMessage(chatID, txt, newLink, kb)
		return
	}

	if strings.HasPrefix(data, "sub_rename_") {
		parts := strings.Split(data, "_") // sub_rename_<id>_<page>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[2], 10, 64)
		page, _ := strconv.Atoi(parts[3])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetRenameTarget(chatID, subID, page)
		b.session.SetState(chatID, StateAwaitingSubRename)
		reply := tgbotapi.NewMessage(chatID, "✏️ لطفاً نام جدید و غیرتکراری برای این اشتراک وارد کنید:")
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "sub_conns_") {
		parts := strings.Split(data, "_") // sub_conns_<id>_<page>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[2], 10, 64)
		page, _ := strconv.Atoi(parts[3])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conns, cErr := b.client.GetSubConnections(ctx, subID)
		if cErr != nil || conns == nil {
			b.sendSimpleMessage(chatID, FormatBackendError(cErr))
			return
		}
		var sb strings.Builder
		devLimit := "نامحدود"
		if conns.DeviceLimit > 0 {
			devLimit = fmt.Sprintf("%d", conns.DeviceLimit)
		}
		speedStr := "نامحدود"
		if conns.SpeedLimit > 0 {
			speedStr = FormatTraffic(conns.SpeedLimit) + "/s"
		}
		sb.WriteString(fmt.Sprintf("📱 *دستگاه‌های متصل:* `%d / %s`\n⚡ *محدودیت سرعت:* `%s`\n\n", conns.OnlineCount, devLimit, speedStr))
		if len(conns.OnlineConnections) > 0 {
			sb.WriteString("🔗 *اتصالات فعال:*\n")
			for _, oc := range conns.OnlineConnections {
				sb.WriteString(fmt.Sprintf("- `%s` | %s | %s\n", escapeMarkdown(oc.IP), escapeMarkdown(oc.Protocol), escapeMarkdown(oc.ServerName)))
			}
			sb.WriteString("\n")
		} else {
			sb.WriteString("🔗 در حال حاضر هیچ دستگاه فعالی متصل نیست.\n\n")
		}
		if len(conns.Servers) > 0 {
			sb.WriteString("📡 *وضعیت سرورهای مجاز:*\n")
			for _, srv := range conns.Servers {
				st := "🟢 آنلاین"
				if !srv.Online {
					st = "🔴 آفلاین"
				}
				sb.WriteString(fmt.Sprintf("• %s — %s\n", escapeMarkdown(srv.Name), st))
			}
		}
		backKb := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔙 بازگشت به اشتراک", fmt.Sprintf("sub_detail_%d_%d", subID, page))),
		)
		msg := tgbotapi.NewMessage(chatID, sb.String())
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = backKb
		b.sendChattableWithMarkdownFallback(chatID, msg)
		return
	}

	if strings.HasPrefix(data, "sub_traffic_") {
		parts := strings.Split(data, "_") // sub_traffic_<id>_<page>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[2], 10, 64)
		page, _ := strconv.Atoi(parts[3])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		logsResp, lErr := b.client.GetSubTrafficLogs(ctx, subID, 7)
		if lErr != nil || logsResp == nil {
			b.sendSimpleMessage(chatID, FormatBackendError(lErr))
			return
		}
		var sb strings.Builder
		sb.WriteString("📊 *گزارش مصرف ۷ روز اخیر:*\n\n")
		if len(logsResp.List) == 0 {
			sb.WriteString("مصرفی در ۷ روز گذشته ثبت نشده است.")
		} else {
			for _, d := range logsResp.List {
				dateLabel := d.Date
				if len(dateLabel) > 10 {
					dateLabel = dateLabel[:10]
				}
				sb.WriteString(fmt.Sprintf("📅 `%s` — کل: *%s* (⬇️ %s | ⬆️ %s)\n",
					dateLabel, FormatTraffic(d.Total), FormatTraffic(d.Download), FormatTraffic(d.Upload)))
			}
		}
		backKb := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔙 بازگشت به اشتراک", fmt.Sprintf("sub_detail_%d_%d", subID, page))),
		)
		msg := tgbotapi.NewMessage(chatID, sb.String())
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = backKb
		b.sendChattableWithMarkdownFallback(chatID, msg)
		return
	}

	if strings.HasPrefix(data, "sub_apps_os_") {
		parts := strings.Split(data, "_") // sub_apps_os_<id>_<page>_<os>
		if len(parts) < 6 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		osName := parts[5]
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		var appText string
		switch osName {
		case "android":
			appText = "🤖 *برنامه‌های پیشنهادی اندروید:*\n\n• *v2rayNG* (Google Play / GitHub)\n• *Hiddify* (Google Play / GitHub)\n• *Sing-Box* (Google Play)\n\nلینک اشتراک خود را کپی کرده و در برنامه گزینه *Import from Clipboard* را بزنید."
		case "ios":
			appText = "🍎 *برنامه‌های پیشنهادی آیفون (iOS):*\n\n• *Streisand* (App Store)\n• *V2Box* (App Store)\n• *Sing-Box* (App Store)\n\nلینک اشتراک را کپی کرده و در برنامه اضافه کنید."
		case "windows":
			appText = "🪟 *برنامه‌های پیشنهادی ویندوز:*\n\n• *Hiddify Desktop* (GitHub)\n• *v2rayN* (GitHub)\n• *Clash Verge Rev* (GitHub)"
		case "mac":
			appText = "💻 *برنامه‌های پیشنهادی مک (macOS):*\n\n• *Hiddify* (GitHub)\n• *Sing-Box* (App Store)\n• *Streisand* (Apple Silicon)"
		case "linux":
			appText = "🐧 *برنامه‌های پیشنهادی لینوکس:*\n\n• *Hiddify* (AppImage / Deb)\n• *Sing-Box* / *Clash Verge Rev*"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		u, _ := b.db.GetUser(chatID)
		var statusURL string
		var subLink string
		var nodeTags []string
		if u != nil {
			if subs, sErr := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 100); sErr == nil && subs != nil {
				for _, item := range subs.List {
					if item.ID == subID {
						statusURL = b.getSubStatusPageURL(item.Token)
						subLink = b.getSubscribeLink(item.Token)
						nodeTags = item.Subscribe.NodeTags
						break
					}
				}
			}
		}

		// Try dynamic apps from /v1/common/client first (matching user dashboard)
		var rows [][]TelegramInlineKeyboardButton
		clientsResp, cErr := b.client.GetSubscribeClients(ctx, nodeTags)
		if cErr == nil && clientsResp != nil && len(clientsResp.List) > 0 {
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("📲 *برنامه‌های پیشنهادی (%s):*\n\n", strings.ToUpper(osName)))
			count := 0
			for _, app := range clientsResp.List {
				if !app.Enabled {
					continue
				}
				var dl string
				switch osName {
				case "android":
					dl = app.DownloadLink.Android
				case "ios":
					dl = app.DownloadLink.IOS
				case "windows":
					dl = app.DownloadLink.Windows
				case "mac":
					dl = app.DownloadLink.MacOS
				case "linux":
					dl = app.DownloadLink.Linux
				}
				if strings.TrimSpace(dl) == "" {
					continue
				}
				count++
				desc := strings.TrimSpace(app.Description)
				if desc != "" {
					sb.WriteString(fmt.Sprintf("%d. *%s* — %s\n", count, escapeMarkdown(app.Name), escapeMarkdown(desc)))
				} else {
					sb.WriteString(fmt.Sprintf("%d. *%s*\n", count, escapeMarkdown(app.Name)))
				}
				if strings.HasPrefix(dl, "https://") || strings.HasPrefix(dl, "http://") {
					rows = append(rows, []TelegramInlineKeyboardButton{
						inlineBtnURL(fmt.Sprintf("⬇️ دانلود %s", app.Name), dl, "primary"),
					})
				}
				if subLink != "" {
					appSubURL := subLink
					if strings.TrimSpace(app.MatchQuery) != "" {
						sep := "?"
						if strings.Contains(appSubURL, "?") {
							sep = "&"
						}
						appSubURL = fmt.Sprintf("%s%s%s=1", appSubURL, sep, app.MatchQuery)
					}
					if len(appSubURL) <= 256 {
						rows = append(rows, []TelegramInlineKeyboardButton{
							inlineBtnCopy(fmt.Sprintf("📋 کپی لینک برای %s", app.Name), appSubURL, "success"),
						})
					}
				}
			}
			if count > 0 {
				sb.WriteString("\nلینک اشتراک را کپی کرده و در برنامه وارد کنید.")
				appText = sb.String()
			}
		}

		if statusURL != "" {
			rows = append(rows, []TelegramInlineKeyboardButton{
				inlineBtnURL("🌐 باز کردن صفحه اتصال و دانلود مستقیم", statusURL, "primary"),
			})
		}
		rows = append(rows, []TelegramInlineKeyboardButton{
			inlineBtnData("🔙 بازگشت", fmt.Sprintf("sub_apps_%d_%d", subID, page), ""),
		})
		msg := tgbotapi.NewMessage(chatID, appText)
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
		b.sendChattableWithMarkdownFallback(chatID, msg)
		return
	}

	if strings.HasPrefix(data, "sub_apps_") {
		parts := strings.Split(data, "_") // sub_apps_<id>_<page>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[2], 10, 64)
		page, _ := strconv.Atoi(parts[3])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		msg := tgbotapi.NewMessage(chatID, "📲 *انتخاب سیستم‌عامل*\n\nلطفاً سیستم‌عامل دستگاه خود را برای دریافت برنامه و راهنمای اتصال انتخاب کنید:")
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = AppOSPickerKeyboard(subID, page)
		b.api.Send(msg)
		return
	}

	if strings.HasPrefix(data, "sub_addtraffic_confirm_") {
		parts := strings.Split(data, "_") // sub_addtraffic_confirm_<id>_<page>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		kb := SubscriptionActionConfirmKeyboard("sub_addtraffic", subID, page)
		msg := tgbotapi.NewMessage(chatID, "➕ *تایید خرید حجم اضافه*\n\nحجم پلان شما با کسر هزینه از کیف پول به حجم باقی‌مانده فعلی اضافه می‌شود (بدون تغییر لینک اشتراک).\nآیا تایید می‌کنید؟")
		msg.ParseMode = tgbotapi.ModeMarkdown
		msg.ReplyMarkup = kb
		b.api.Send(msg)
		return
	}

	if strings.HasPrefix(data, "sub_addtraffic_exec_") {
		if !b.session.TryLock(chatID) {
			b.answerCallback(cb.ID, "درخواست شما در حال پردازش است...", true)
			return
		}
		defer b.session.Unlock(chatID)
		parts := strings.Split(data, "_") // sub_addtraffic_exec_<id>_<page>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err := strconv.ParseInt(parts[3], 10, 64)
		page, _ := strconv.Atoi(parts[4])
		if err != nil || subID <= 0 {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		falseVal := false
		renewResp, err := b.client.RenewUserSubscribe(ctx, &backend.RenewUserSubscribeRequest{
			UserSubscribeID:   subID,
			ChargeFromBalance: true,
			ResetTraffic:      &falseVal,
		})
		if err != nil {
			b.answerCallback(cb.ID, "❌ خطا در خرید حجم اضافه", true)
			reply := tgbotapi.NewMessage(chatID, FormatBackendError(err))
			reply.ParseMode = tgbotapi.ModeMarkdown
			b.api.Send(reply)
			return
		}
		b.answerCallback(cb.ID, "✅ حجم اضافه با موفقیت افزوده شد!", false)
		u, _ := b.db.GetUser(chatID)
		if u != nil {
			if subs, sErr := b.client.GetUserSubscriptions(ctx, u.UserID, 1, 100); sErr == nil && subs != nil {
				for i, item := range subs.List {
					if item.ID == renewResp.UserSubscribeID {
						nodes, _ := b.client.GetDownloadNodes(ctx, item.ID)
						ps := analyzeDownloadNodes(nodes)
						subLink := b.getSubscribeLink(item.Token)
						statusURL := b.getSubStatusPageURL(item.Token)
						text := "✅ *حجم اضافه به اشتراک شما افزوده شد!*\n\n" + BuildSubscriptionDetailTextWithBot(b, &subs.List[i], subLink, getLang(cb.From))
						kb := SubscriptionDetailKeyboardWithActions(item.ID, ps.HasOpenVPN, ps.HasWireGuard, page, statusURL)
						b.sendSubscriptionMessage(chatID, text, subLink, kb)
						return
					}
				}
			}
		}
		b.sendSimpleMessage(chatID, "✅ حجم اضافه با موفقیت به اشتراک شما افزوده شد.")
		return
	}

	if data == "user_wallet_history" {
		b.answerCallback(cb.ID, "", false)
		u, _ := b.db.GetUser(chatID)
		if u == nil {
			b.sendSimpleMessage(chatID, MsgGeneralError)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rate := b.rateMgr.GetRate(ctx, b.client)
		orders, oErr := b.client.GetUserOrders(ctx, u.UserID, 1, 5)
		logs, lErr := b.client.GetUserBalanceLogs(ctx, u.UserID, 1, 5)
		var sb strings.Builder
		sb.WriteString("🧾 *تاریخچه سفارش‌های شارژ و تراکنش‌ها:*\n\n")
		if oErr == nil && orders != nil && len(orders.List) > 0 {
			sb.WriteString("💳 *آخرین درخواست‌های شارژ:*\n")
			for _, ord := range orders.List {
				sb.WriteString(fmt.Sprintf("• `%s` — %s تومان (%s)\n", ord.OrderNo, FormatMoney(ord.OriginalAmount), ord.Status))
			}
			sb.WriteString("\n")
		}
		if lErr == nil && logs != nil && len(logs.List) > 0 {
			sb.WriteString("📒 *آخرین تراکنش‌های کیف پول:*\n")
			for _, lg := range logs.List {
				sign := "+"
				if lg.Amount < 0 {
					sign = "-"
				}
				absAmt := lg.Amount
				if absAmt < 0 {
					absAmt = -absAmt
				}
				sb.WriteString(fmt.Sprintf("• %s%s (موجودی: %s)\n", sign, FormatUserBalance(absAmt, rate), FormatUserBalance(lg.Balance, rate)))
			}
		}
		if (oErr != nil || orders == nil || len(orders.List) == 0) && (lErr != nil || logs == nil || len(logs.List) == 0) {
			sb.WriteString("هنوز تراکنشی ثبت نشده است.")
		}
		msg := tgbotapi.NewMessage(chatID, sb.String())
		msg.ParseMode = tgbotapi.ModeMarkdown
		b.sendChattableWithMarkdownFallback(chatID, msg)
		return
	}

	if data == "user_send_support" {
		b.answerCallback(cb.ID, "", false)
		b.session.SetState(chatID, StateAwaitingSupportTicket)
		reply := tgbotapi.NewMessage(chatID, "💬 لطفاً پیام، سوال یا تصویر مشکل خود را ارسال کنید تا مستقیماً برای پشتیبانی فرستاده شود:")
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "admin_reply_user_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		idParts := strings.Split(strings.TrimPrefix(data, "admin_reply_user_"), "_")
		targetChat, err := strconv.ParseInt(idParts[0], 10, 64)
		if err != nil || targetChat <= 0 {
			b.answerCallback(cb.ID, "شناسه کاربر نامعتبر است.", true)
			return
		}
		var ticketID int64
		if len(idParts) >= 2 {
			ticketID, _ = strconv.ParseInt(idParts[1], 10, 64)
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetReplyTarget(chatID, targetChat, ticketID)
		b.session.SetState(chatID, StateAdminAwaitingSupportReply)
		reply := tgbotapi.NewMessage(chatID, fmt.Sprintf("↩️ پاسخ خود برای کاربر `%d` را بنویسید:", targetChat))
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	// 1. Select Tag/Category Flow
	if strings.HasPrefix(data, "select_tag_") {
		tag := strings.TrimPrefix(data, "select_tag_")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil {
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		var plans []backend.ResellerSubscribePlan
		for _, p := range apiResp.List {
			if p.Show {
				if b.cfg.BotID > 0 && p.BotID > 0 && p.BotID != b.cfg.BotID {
					continue
				}
				hasTag := false
				for _, t := range p.NodeTags {
					if strings.TrimSpace(t) == tag {
						hasTag = true
						break
					}
				}
				if hasTag {
					plans = append(plans, p)
				}
			}
		}

		sort.Slice(plans, func(i, j int) bool {
			if plans[i].Traffic != plans[j].Traffic {
				return plans[i].Traffic < plans[j].Traffic
			}
			return plans[i].DeviceLimit < plans[j].DeviceLimit
		})

		disp, err := b.db.GetTagMapping(tag)
		if err != nil || disp == "" {
			disp = tag
		}

		b.answerCallback(cb.ID, "", false)
		markup := PlansInlineKeyboard(plans, tag)
		b.editMessageTextWithCustomMarkup(chatID, messageID, fmt.Sprintf("🛒 *پلان‌های بخش %s:*", escapeMarkdown(disp)), tgbotapi.ModeMarkdown, markup)
		return
	}

	// 2. Handle Plan Selection and Purchase flows
	if strings.HasPrefix(data, "plan_detail_") {
		parts := strings.Split(data, "_") // plan_detail_<id> or plan_detail_<id>_<tag>
		if len(parts) < 3 {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}
		planID, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}
		var tag string
		if len(parts) >= 4 {
			tag = parts[3]
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil {
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		var selectedPlan *backend.ResellerSubscribePlan
		for i, plan := range apiResp.List {
			if plan.ID == planID {
				selectedPlan = &apiResp.List[i]
				break
			}
		}

		if selectedPlan == nil {
			b.answerCallback(cb.ID, "پلان یافت نشد.", true)
			return
		}

		userRegisterResp, err := b.client.RegisterUser(ctx, &backend.UserRegisterRequest{
			TelegramID: chatID,
		})
		if err != nil {
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		rate := b.rateMgr.GetRate(ctx, b.client)
		b.answerCallback(cb.ID, "", false)
		deviceLabel := "نامحدود"
		if selectedPlan.DeviceLimit > 0 {
			deviceLabel = fmt.Sprintf("%d دستگاه", selectedPlan.DeviceLimit)
		}
		desc := strings.TrimSpace(selectedPlan.Description)
		if desc == "" {
			desc = "—"
		}
		defaultText := fmt.Sprintf(MsgPlanDetail,
			escapeMarkdown(selectedPlan.Name),
			FormatTraffic(selectedPlan.Traffic),
			escapeMarkdown(formatUnitTimeLabel(selectedPlan.UnitTime)),
			deviceLabel,
			FormatMoney(selectedPlan.UnitPrice),
			escapeMarkdown(desc),
			FormatUserBalance(getUserBalance(userRegisterResp), rate),
		)
		text := b.renderSectionMessage("plan_detail", defaultText, map[string]string{
			"plan_name":    escapeMarkdown(selectedPlan.Name),
			"traffic":      FormatTraffic(selectedPlan.Traffic),
			"duration":     escapeMarkdown(formatUnitTimeLabel(selectedPlan.UnitTime)),
			"device_limit": deviceLabel,
			"price":        FormatMoney(selectedPlan.UnitPrice),
			"description":  escapeMarkdown(desc),
			"balance":      FormatUserBalance(getUserBalance(userRegisterResp), rate),
		})

		markup := PlanDetailKeyboard(selectedPlan.ID, tag)
		b.editMessageTextWithCustomMarkup(chatID, cb.Message.MessageID, text, tgbotapi.ModeMarkdown, markup)
		return
	}

	if strings.HasPrefix(data, "plan_coupon_") {
		parts := strings.Split(data, "_") // plan_coupon_<id> or plan_coupon_<id>_<tag>
		if len(parts) < 3 {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}
		planID, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || planID <= 0 {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}
		var tag string
		if len(parts) >= 4 {
			tag = parts[3]
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetPurchasingPlanContext(chatID, planID, tag)
		b.session.SetState(chatID, StateAwaitingCouponCode)
		reply := tgbotapi.NewMessage(chatID, "🎟️ لطفاً کد تخفیف خود را وارد کنید (یا برای ادامه بدون کد، دکمه بازگشت را بزنید):")
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "plan_buy_confirm_") {
		parts := strings.Split(data, "_") // plan_buy_confirm_<id> or plan_buy_confirm_<id>_<tag>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}
		planID, err := strconv.ParseInt(parts[3], 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}
		var tag string
		if len(parts) >= 5 {
			tag = parts[4]
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil {
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		var selectedPlan *backend.ResellerSubscribePlan
		for i, plan := range apiResp.List {
			if plan.ID == planID {
				selectedPlan = &apiResp.List[i]
				break
			}
		}

		if selectedPlan == nil {
			b.answerCallback(cb.ID, "پلان یافت نشد.", true)
			return
		}

		b.answerCallback(cb.ID, "", false)
		finalPrice := selectedPlan.UnitPrice
		couponLine := ""
		sess := b.session.Get(chatID)
		if sess.PurchasingPlanID == selectedPlan.ID && strings.TrimSpace(sess.PurchasingCouponCode) != "" {
			u, _ := b.db.GetUser(chatID)
			var uid int64
			if u != nil {
				uid = u.UserID
			}
			if vc, vErr := b.client.ValidateCoupon(ctx, &backend.ValidateCouponRequest{
				Code:        sess.PurchasingCouponCode,
				SubscribeID: selectedPlan.ID,
				UserID:      uid,
			}); vErr == nil && vc != nil && vc.Valid {
				finalPrice = vc.FinalPrice
				couponLine = fmt.Sprintf("\n• کد تخفیف: `%s` (-%s تومان)", escapeMarkdown(vc.Code), FormatMoney(vc.DiscountAmount))
			}
		} else {
			b.session.SetPurchasingCoupon(chatID, "")
		}
		defaultText := fmt.Sprintf("📋 *تأیید خرید اشتراک*\n\nآیا از خرید پلان *%s* به مبلغ *%s* تومان اطمینان دارید؟%s",
			escapeMarkdown(selectedPlan.Name),
			FormatMoney(finalPrice),
			couponLine,
		)
		text := b.renderSectionMessage("plan_confirm", defaultText, map[string]string{
			"plan_name": escapeMarkdown(selectedPlan.Name),
			"traffic":   FormatTraffic(selectedPlan.Traffic),
			"duration":  escapeMarkdown(formatUnitTimeLabel(selectedPlan.UnitTime)),
			"price":     FormatMoney(finalPrice),
		})

		markup := PurchaseConfirmKeyboard(selectedPlan.ID, tag)
		b.editMessageTextWithCustomMarkup(chatID, cb.Message.MessageID, text, tgbotapi.ModeMarkdown, markup)
		return
	}

	if data == "plan_cancel" {
		b.answerCallback(cb.ID, "خرید لغو شد.", false)
		editMsg := tgbotapi.NewEditMessageText(chatID, cb.Message.MessageID, "❌ خرید لغو شد.")
		b.api.Send(editMsg)
		return
	}

	if strings.HasPrefix(data, "plan_buy_") {
		if !b.session.TryLock(chatID) {
			b.answerCallback(cb.ID, "درخواست شما در حال پردازش است...", true)
			return
		}
		defer b.session.Unlock(chatID)

		idStr := strings.TrimPrefix(data, "plan_buy_")
		planID, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "پلان نامعتبر است.", true)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil {
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		var selectedPlan *backend.ResellerSubscribePlan
		for i, plan := range apiResp.List {
			if plan.ID == planID {
				selectedPlan = &apiResp.List[i]
				break
			}
		}

		if selectedPlan == nil {
			b.answerCallback(cb.ID, "پلان یافت نشد.", true)
			return
		}

		userRegisterResp, err := b.client.RegisterUser(ctx, &backend.UserRegisterRequest{
			TelegramID: chatID,
		})
		if err != nil {
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		rate := b.rateMgr.GetRate(ctx, b.client)
		userBal := getUserBalance(userRegisterResp)
		var insufficient bool
		if rate > 0 {
			userBalanceToman := int64(float64(userBal) * rate / 100.0)
			insufficient = userBalanceToman < selectedPlan.UnitPrice
		} else {
			insufficient = userBal <= 0
		}

		if insufficient {
			b.answerCallback(cb.ID, "موجودی کافی نیست.", true)
			b.session.SetState(chatID, StateNone)
			text := fmt.Sprintf(MsgInsufficientBalance,
				FormatUserBalance(userBal, rate),
				FormatMoney(selectedPlan.UnitPrice),
			)
			b.editMessageTextWithCustomMarkup(chatID, messageID, text, tgbotapi.ModeMarkdown, InsufficientBalanceInlineKeyboard())
			return
		}

		b.session.SetPurchasingPlan(chatID, selectedPlan.ID, selectedPlan.Name, selectedPlan.UnitTime)
		b.session.SetState(chatID, StateAwaitingSubCustomName)

		b.answerCallback(cb.ID, "", false)
		reply := tgbotapi.NewMessage(chatID, Tr(getLang(cb.From), "ask_sub_custom_name"))
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "cfg:") {
		parts := strings.Split(data, ":") // cfg:<subID>:<nodeID>:<format>
		if len(parts) < 4 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		subID, err1 := strconv.ParseInt(parts[1], 10, 64)
		nodeID, err2 := strconv.ParseInt(parts[2], 10, 64)
		fmtStr := parts[3]
		if err1 != nil || err2 != nil || subID <= 0 || nodeID <= 0 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "در حال دریافت فایل تنظیمات...", false)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		b.sendProfileDocument(ctx, chatID, subID, nodeID, fmtStr)
		return
	}

	if strings.HasPrefix(data, "dl_ovpn_") || strings.HasPrefix(data, "dl_wg_") || strings.HasPrefix(data, "dl_ikev2_") || strings.HasPrefix(data, "dl_l2tp_") || strings.HasPrefix(data, "dl_ssh_") {
		parts := strings.Split(data, "_")
		if len(parts) < 3 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}

		protoKey := parts[1]
		format := protoKey
		switch protoKey {
		case "ovpn":
			format = "openvpn"
		case "wg":
			format = "wireguard"
		case "ssh":
			format = "ssh-txt"
		}

		subID, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "شناسه اشتراک نامعتبر است.", true)
			return
		}

		page := 1
		var nodeID int64
		if len(parts) == 4 {
			if p, err := strconv.Atoi(parts[3]); err == nil && p > 0 {
				page = p
			}
		} else if len(parts) >= 5 {
			if nid, err := strconv.ParseInt(parts[3], 10, 64); err == nil {
				nodeID = nid
			}
			if p, err := strconv.Atoi(parts[4]); err == nil && p > 0 {
				page = p
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		if nodeID > 0 {
			if protoKey == "ikev2" || protoKey == "l2tp" {
				b.answerCallback(cb.ID, "", false)
				msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("📥 *انتخاب فرمت %s:*", strings.ToUpper(protoKey)))
				msg.ParseMode = tgbotapi.ModeMarkdown
				msg.ReplyMarkup = NativeFormatPickerKeyboard(subID, nodeID, protoKey, page)
				b.api.Send(msg)
				return
			}
			b.answerCallback(cb.ID, "در حال دریافت فایل تنظیمات...", false)
			b.sendProfileDocument(ctx, chatID, subID, nodeID, format)
			return
		}

		nodes, err := b.client.GetDownloadNodes(ctx, subID)
		if err != nil || len(nodes) == 0 {
			b.answerCallback(cb.ID, Tr(getLang(cb.From), "no_nodes_found"), true)
			return
		}

		ps := analyzeDownloadNodes(nodes)
		var matching []backend.DownloadNode
		switch protoKey {
		case "ovpn":
			matching = ps.OpenVPNNodes
		case "wg":
			matching = ps.WireGuardNodes
		case "ikev2":
			matching = ps.IKEv2Nodes
		case "l2tp":
			matching = ps.L2TPNodes
		case "ssh":
			matching = ps.SSHNodes
		}

		if len(matching) == 0 {
			b.answerCallback(cb.ID, Tr(getLang(cb.From), "no_nodes_found"), true)
			return
		}

		if len(matching) == 1 {
			if protoKey == "ikev2" || protoKey == "l2tp" {
				b.answerCallback(cb.ID, "", false)
				msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("📥 *انتخاب فرمت %s (%s):*", strings.ToUpper(protoKey), escapeMarkdown(matching[0].Name)))
				msg.ParseMode = tgbotapi.ModeMarkdown
				msg.ReplyMarkup = NativeFormatPickerKeyboard(subID, matching[0].NodeID, protoKey, page)
				b.api.Send(msg)
				return
			}
			b.answerCallback(cb.ID, "در حال دریافت فایل تنظیمات...", false)
			b.sendProfileDocument(ctx, chatID, subID, matching[0].NodeID, format)
			return
		}

		b.answerCallback(cb.ID, "", false)
		prompt := Tr(getLang(cb.From), "select_node_prompt")
		replyMarkup := NodePickerKeyboard(subID, format, matching, page)
		reply := tgbotapi.NewMessage(chatID, prompt)
		reply.ReplyMarkup = replyMarkup
		b.api.Send(reply)
		return
	}

	// 3. Handle Admin Approval and Rejection flows
	if strings.HasPrefix(data, "admin_approve_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}

		reqIDStr := strings.TrimPrefix(data, "admin_approve_")
		reqID, err := strconv.ParseInt(reqIDStr, 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "شناسه درخواست نامعتبر است.", true)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		err = b.client.ReviewRecharge(ctx, &backend.RechargeReviewRequest{
			ID:     reqID,
			Action: "approve",
		})
		if err != nil {
			if backend.IsErrorCode(err, 62001) {
				b.answerCallback(cb.ID, Tr(getLang(cb.From), "already_reviewed"), true)
				origText := cb.Message.Caption
				if origText == "" {
					origText = cb.Message.Text
				}
				newText := origText + "\n\n" + Tr(getLang(cb.From), "already_reviewed")
				b.updateMessageTextOrCaption(chatID, cb.Message.MessageID, newText)
				return
			}
			log.Printf("Backend review recharge approve error for order %d: %v", reqID, err)
			b.answerCallback(cb.ID, MsgGeneralError, true)
			return
		}

		b.answerCallback(cb.ID, "تأیید شد.", false)

		adminUser := cb.From.FirstName
		if cb.From.LastName != "" {
			adminUser += " " + cb.From.LastName
		}
		if cb.From.UserName != "" {
			adminUser += " (@" + cb.From.UserName + ")"
		}

		origText := cb.Message.Caption
		if origText == "" {
			origText = cb.Message.Text
		}
		newText := origText + fmt.Sprintf("\n\n✅ *تأیید شد توسط:* %s\n*زمان:* %s", escapeMarkdown(adminUser), time.Now().Format("15:04:05"))
		b.updateMessageTextOrCaption(chatID, cb.Message.MessageID, newText)

		// Send customer DM immediately & mark notified in SQLite
		listResp, err := b.client.GetRechargeList(ctx, "customer_topup", "", 1, 100)
		if err == nil && listResp != nil {
			for _, order := range listResp.List {
				if order.ID == reqID {
					user, err := b.db.GetUserByBackendID(order.CustomerUserID)
					if err == nil && user != nil {
						msgText := Tr(getLang(&tgbotapi.User{ID: user.TelegramID}), "balance_credited", FormatMoney(order.OriginalAmount))
						b.sendSimpleMessage(user.TelegramID, msgText)
						_ = b.db.SaveRechargeNotified(order.ID, "approved")
					}
					break
				}
			}
		}
		return
	}

	if strings.HasPrefix(data, "admin_reject_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}

		reqIDStr := strings.TrimPrefix(data, "admin_reject_")
		reqID, err := strconv.ParseInt(reqIDStr, 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "شناسه درخواست نامعتبر است.", true)
			return
		}

		b.answerCallback(cb.ID, "", false)
		b.session.SetState(chatID, StateAdminAwaitingRejectReason)
		b.session.SetRejectOrderID(chatID, reqID)

		reply := tgbotapi.NewMessage(chatID, Tr(getLang(cb.From), "reject_reason_prompt"))
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	// 3. Handle Admin Plan Panel actions
	if data == "admin_plan_noop" {
		b.answerCallback(cb.ID, "", false)
		return
	}

	if data == "admin_plan_add" {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pools, err := b.client.GetResellerSubscriptions(ctx)
		if err == nil && len(pools) > 0 {
			kb := AdminPoolsInlineKeyboard(pools)
			if len(kb.InlineKeyboard) > 0 {
				reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingPlanSubscribeID)
				reply.ParseMode = tgbotapi.ModeMarkdown
				reply.ReplyMarkup = kb
				b.api.Send(reply)
				b.session.SetState(chatID, StateAdminAwaitingPlanSubscribeID)
				return
			}
		}

		// Fallback to manual pool ID entry
		reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingPlanSubscribeID)
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)

		b.session.SetState(chatID, StateAdminAwaitingPlanSubscribeID)
		return
	}

	if strings.HasPrefix(data, "admin_plan_pool_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		poolStr := strings.TrimPrefix(data, "admin_plan_pool_")
		poolID, err := strconv.Atoi(poolStr)
		if err != nil || poolID <= 0 {
			b.answerCallback(cb.ID, "شناسه استخر معتبر نیست.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetTempPlanSubscribeID(chatID, poolID)
		b.session.SetState(chatID, StateAdminAwaitingPlanName)
		reply := tgbotapi.NewMessage(chatID, MsgAdminAwaitingPlanName)
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "admin_plan_toggle_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		idStr := strings.TrimPrefix(data, "admin_plan_toggle_")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || id <= 0 {
			b.answerCallback(cb.ID, "شناسه پلان معتبر نیست.", true)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		apiResp, err := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if err != nil || apiResp == nil {
			b.answerCallback(cb.ID, "خطا در دریافت پلان‌ها.", true)
			return
		}
		var target *backend.ResellerSubscribePlan
		for i := range apiResp.List {
			if apiResp.List[i].ID == id {
				target = &apiResp.List[i]
				break
			}
		}
		if target == nil {
			b.answerCallback(cb.ID, "پلان یافت نشد.", true)
			return
		}
		newShow := !target.Show
		err = b.client.UpdateResellerSubscribe(ctx, &backend.UpdateResellerSubscribeRequest{
			ID:                     target.ID,
			Name:                   target.Name,
			Language:               target.Language,
			Description:            target.Description,
			UnitPrice:              target.UnitPrice,
			UnitTime:               target.UnitTime,
			Traffic:                target.Traffic,
			SpeedLimit:             target.SpeedLimit,
			DeviceLimit:            target.DeviceLimit,
			ResellerSubscriptionID: target.ResellerSubscriptionID,
			BotID:                  target.BotID,
			Show:                   newShow,
			Sell:                   target.Sell,
		})
		if err != nil {
			b.answerCallback(cb.ID, "خطا در بروزرسانی وضعیت پلان.", true)
			return
		}
		b.answerCallback(cb.ID, "✅ وضعیت نمایش پلان تغییر کرد.", false)
		updatedResp, _ := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if updatedResp != nil {
			var filtered []backend.ResellerSubscribePlan
			for _, p := range updatedResp.List {
				if b.cfg.BotID > 0 && p.BotID > 0 && p.BotID != b.cfg.BotID {
					continue
				}
				filtered = append(filtered, p)
			}
			editMsg := tgbotapi.NewEditMessageReplyMarkup(chatID, cb.Message.MessageID, AdminPlansInlineKeyboard(filtered))
			b.api.Send(editMsg)
		}
		return
	}

	if strings.HasPrefix(data, "admin_plan_del_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		idStr := strings.TrimPrefix(data, "admin_plan_del_")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			b.answerCallback(cb.ID, "شناسه پلان معتبر نیست.", true)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		err = b.client.DeleteResellerSubscribe(ctx, &backend.DeleteResellerSubscribeRequest{ID: id})
		if err != nil {
			log.Printf("Failed to delete plan %d from backend: %v", id, err)
			b.answerCallback(cb.ID, "خطا در حذف پلان از سرور.", true)
			return
		}

		b.answerCallback(cb.ID, MsgAdminPlanDeleted, false)

		// Reload plans list
		apiResp, _ := b.client.GetResellerSubscribeList(ctx, 1, 100)
		if apiResp != nil {
			markup := AdminPlansInlineKeyboard(apiResp.List)
			editMsg := tgbotapi.NewEditMessageReplyMarkup(chatID, cb.Message.MessageID, markup)
			b.api.Send(editMsg)
		}
		return
	}

	if strings.HasPrefix(data, "admin_tag_edit_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		tag := strings.TrimPrefix(data, "admin_tag_edit_")

		reply := tgbotapi.NewMessage(chatID, fmt.Sprintf("✏️ لطفاً نام نمایشی جدید برای دسته '%s' را ارسال کنید:", tag))
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)

		b.session.SetState(chatID, StateAdminAwaitingTagDisplayName)
		b.session.SetTempPlanName(chatID, tag) // TempPlanName stores original tag name
		return
	}

	if data == "staff_noop" {
		b.answerCallback(cb.ID, "", false)
		return
	}

	if data == "staff_add" {
		if !b.isOwner(chatID) {
			b.answerCallback(cb.ID, Tr(getLang(cb.From), "staff_owner_only"), true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetState(chatID, StateAdminAwaitingStaffAdd)
		b.sendSimpleMessage(chatID, Tr(getLang(cb.From), "awaiting_staff_add"))
		return
	}

	if strings.HasPrefix(data, "staff_remove_") {
		if !b.isOwner(chatID) {
			b.answerCallback(cb.ID, Tr(getLang(cb.From), "staff_owner_only"), true)
			return
		}
		idStr := strings.TrimPrefix(data, "staff_remove_")
		targetID, _ := strconv.ParseInt(idStr, 10, 64)
		if targetID > 0 {
			_ = b.db.RemoveStaff(targetID)
			b.syncStaffToBackend()
		}
		b.answerCallback(cb.ID, Tr(getLang(cb.From), "staff_removed_success"), false)

		staffList, _ := b.db.GetStaffList()
		editMsg := tgbotapi.NewEditMessageReplyMarkup(chatID, cb.Message.MessageID, StaffInlineKeyboard(staffList))
		b.api.Send(editMsg)
		return
	}

	if strings.HasPrefix(data, "admin_user_balance_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		idStr := strings.TrimPrefix(data, "admin_user_balance_")
		uid, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || uid <= 0 {
			b.answerCallback(cb.ID, "شناسه کاربر نامعتبر است.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetTargetUser(chatID, uid, 0)
		b.session.SetState(chatID, StateAdminAwaitingUserCreditAmount)
		reply := tgbotapi.NewMessage(chatID, fmt.Sprintf("💰 مبلغ تغییر موجودی برای کاربر `#%d` را به *تومان* وارد کنید:\n(عدد مثبت برای شارژ مثل `50000` و عدد منفی برای کسر مثل `-20000`)", uid))
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "admin_user_toggle_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		parts := strings.Split(data, "_") // admin_user_toggle_<uid>_<true|false>
		if len(parts) < 5 {
			b.answerCallback(cb.ID, "درخواست نامعتبر است.", true)
			return
		}
		uid, err := strconv.ParseInt(parts[3], 10, 64)
		enable := parts[4] == "true"
		if err != nil || uid <= 0 {
			b.answerCallback(cb.ID, "شناسه کاربر نامعتبر است.", true)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.client.UpdateResellerUser(ctx, &backend.UpdateResellerUserRequest{
			UserID: uid,
			Enable: &enable,
		}); err != nil {
			b.answerCallback(cb.ID, "❌ خطا در تغییر وضعیت کاربر", true)
			return
		}
		statusLabel := "فعال"
		if !enable {
			statusLabel = "مسدود"
		}
		b.answerCallback(cb.ID, fmt.Sprintf("✅ کاربر %s شد.", statusLabel), false)
		b.editMessageReplyMarkupCustom(chatID, cb.Message.MessageID, AdminUserActionsKeyboard(uid, enable))
		return
	}

	if data == "admin_broadcast_cancel" {
		b.session.Clear(chatID)
		b.answerCallback(cb.ID, "لغو شد.", false)
		editMsg := tgbotapi.NewEditMessageText(chatID, cb.Message.MessageID, "❌ ارسال همگانی لغو شد.")
		b.api.Send(editMsg)
		return
	}

	if data == "admin_broadcast_confirm" {
		if !b.isOwner(chatID) {
			b.answerCallback(cb.ID, Tr(getLang(cb.From), "staff_owner_only"), true)
			return
		}
		sess := b.session.Get(chatID)
		text := strings.TrimSpace(sess.BroadcastText)
		b.session.Clear(chatID)
		if text == "" {
			b.answerCallback(cb.ID, "متن پیام یافت نشد.", true)
			return
		}
		b.answerCallback(cb.ID, "در حال ارسال...", false)
		users, err := b.db.GetAllUsers()
		if err != nil || len(users) == 0 {
			b.sendSimpleMessage(chatID, "⚠️ هیچ کاربری برای ارسال یافت نشد.")
			return
		}
		go func(targetUsers []int64, body string, adminChat int64) {
			sent, failed := 0, 0
			for _, tgID := range targetUsers {
				m := tgbotapi.NewMessage(tgID, body)
				if _, sErr := b.api.Send(m); sErr != nil {
					failed++
				} else {
					sent++
				}
				time.Sleep(40 * time.Millisecond)
			}
			sendTgFalse := false
			logCtx, logCancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = b.client.CreateAnnouncement(logCtx, &backend.CreateAnnouncementRequest{
				BotID:        b.cfg.BotID,
				Title:        "Bot Broadcast",
				Content:      body,
				TargetType:   "bot",
				SendTelegram: &sendTgFalse,
				SentCount:    int64(sent),
				FailedCount:  int64(failed),
			})
			logCancel()
			b.sendSimpleMessage(adminChat, fmt.Sprintf("📢 ارسال همگانی تکمیل شد.\n✅ موفق: %d\n❌ ناموفق: %d", sent, failed))
		}(func() []int64 {
			ids := make([]int64, 0, len(users))
			for _, u := range users {
				if u.TelegramID > 0 {
					ids = append(ids, u.TelegramID)
				}
			}
			return ids
		}(), text, chatID)
		return
	}

	// Admin Coupons management callbacks
	if data == "admin_coupon_noop" {
		b.answerCallback(cb.ID, "", false)
		return
	}

	if data == "admin_coupon_add" {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		b.answerCallback(cb.ID, "", false)
		b.session.SetState(chatID, StateAdminAwaitingCouponCode)
		reply := tgbotapi.NewMessage(chatID, "🎟️ *ساخت کد تخفیف جدید*\n\nلطفاً کد تخفیف دلخواه را وارد کنید (مثلاً: `VIP20` یا `-` برای ساخت خودکار):")
		reply.ParseMode = tgbotapi.ModeMarkdown
		reply.ReplyMarkup = BackKeyboard()
		b.api.Send(reply)
		return
	}

	if strings.HasPrefix(data, "admin_coupon_toggle_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(data, "admin_coupon_toggle_"), 10, 64)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cList, err := b.client.GetResellerCoupons(ctx, 1, 50, "")
		if err != nil || cList == nil {
			b.answerCallback(cb.ID, "خطا در دریافت کدها.", true)
			return
		}
		for _, c := range cList.List {
			if c.ID == id {
				nextEnable := !c.Enable
				if uErr := b.client.UpdateResellerCoupon(ctx, &backend.UpdateResellerCouponRequest{
					ID:        c.ID,
					Name:      c.Name,
					Code:      c.Code,
					Count:     c.Count,
					Type:      c.Type,
					Discount:  c.Discount,
					UserLimit: c.UserLimit,
					Subscribe: c.Subscribe,
					Enable:    &nextEnable,
				}); uErr != nil {
					b.answerCallback(cb.ID, "خطا در بروزرسانی کد.", true)
					return
				}
				break
			}
		}
		b.answerCallback(cb.ID, "✅ وضعیت کد تخفیف بروزرسانی شد.", false)
		if updated, uErr := b.client.GetResellerCoupons(ctx, 1, 50, ""); uErr == nil && updated != nil {
			b.editMessageReplyMarkupCustom(chatID, cb.Message.MessageID, AdminCouponsInlineKeyboard(updated.List))
		}
		return
	}

	if strings.HasPrefix(data, "admin_coupon_del_") {
		if !isAdmin {
			b.answerCallback(cb.ID, "شما دسترسی به این بخش را ندارید.", true)
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(data, "admin_coupon_del_"), 10, 64)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.client.DeleteResellerCoupon(ctx, id); err != nil {
			b.answerCallback(cb.ID, "خطا در حذف کد.", true)
			return
		}
		b.answerCallback(cb.ID, "✅ کد تخفیف حذف شد.", false)
		if updated, uErr := b.client.GetResellerCoupons(ctx, 1, 50, ""); uErr == nil && updated != nil {
			b.editMessageReplyMarkupCustom(chatID, cb.Message.MessageID, AdminCouponsInlineKeyboard(updated.List))
		}
		return
	}
}

func (b *Bot) answerCallback(callbackQueryID string, text string, showAlert bool) {
	msg := tgbotapi.NewCallbackWithAlert(callbackQueryID, text)
	msg.ShowAlert = showAlert
	if _, err := b.api.Request(msg); err != nil {
		log.Printf("Failed to answer callback query: %v", err)
	}
}

func (b *Bot) removeInlineKeyboard(chatID int64, messageID int, text string) {
	editMsg := tgbotapi.NewEditMessageReplyMarkup(chatID, messageID, tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}})
	b.api.Send(editMsg)
}

func (b *Bot) updateMessageCaption(chatID int64, messageID int, caption string) {
	editMsg := tgbotapi.NewEditMessageCaption(chatID, messageID, caption)
	editMsg.ParseMode = tgbotapi.ModeMarkdown
	editMsg.ReplyMarkup = &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}}
	b.api.Send(editMsg)
}

func (b *Bot) updateMessageTextOrCaption(chatID int64, messageID int, text string) {
	editCaption := tgbotapi.NewEditMessageCaption(chatID, messageID, text)
	editCaption.ParseMode = tgbotapi.ModeMarkdown
	editCaption.ReplyMarkup = &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}}
	if _, err := b.api.Send(editCaption); err != nil {
		editText := tgbotapi.NewEditMessageText(chatID, messageID, text)
		editText.ParseMode = tgbotapi.ModeMarkdown
		editText.ReplyMarkup = &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}}
		b.api.Send(editText)
	}
}

func calculateExpiryMs(unitTime string) int64 {
	trimmed := strings.ToLower(strings.TrimSpace(unitTime))
	if trimmed == "" || trimmed == "one_time" || trimmed == "onetime" || trimmed == "nolimit" {
		return 0
	}
	now := time.Now()
	var count int = 1
	unit := trimmed
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	if len(parts) >= 2 {
		if c, err := strconv.Atoi(parts[0]); err == nil && c > 0 {
			count = c
			unit = parts[1]
		} else if c, err := strconv.Atoi(parts[1]); err == nil && c > 0 {
			count = c
			unit = parts[0]
		}
	} else if len(parts) == 1 {
		numEnd := 0
		for numEnd < len(parts[0]) && parts[0][numEnd] >= '0' && parts[0][numEnd] <= '9' {
			numEnd++
		}
		if numEnd > 0 && numEnd < len(parts[0]) {
			if c, err := strconv.Atoi(parts[0][:numEnd]); err == nil && c > 0 {
				count = c
				unit = parts[0][numEnd:]
			}
		}
	}

	switch unit {
	case "day":
		return now.AddDate(0, 0, count).UnixMilli()
	case "month":
		return now.AddDate(0, count, 0).UnixMilli()
	case "quarter":
		return now.AddDate(0, count*3, 0).UnixMilli()
	case "half_year":
		return now.AddDate(0, count*6, 0).UnixMilli()
	case "year":
		return now.AddDate(count, 0, 0).UnixMilli()
	default:
		return 0
	}
}

func (b *Bot) sendProfileDocument(ctx context.Context, chatID, subID, nodeID int64, format string) {
	prof, err := b.client.GetUserSubscribeProfile(ctx, subID, nodeID, format)
	if err != nil || prof == nil || len(prof.Content) == 0 {
		b.sendSimpleMessage(chatID, Tr(getLang(nil), "download_profile_error"))
		return
	}

	filename := prof.Filename
	if filename == "" {
		if format == "openvpn" {
			filename = "config.ovpn"
		} else {
			filename = "config.conf"
		}
	}

	if format == "ssh-txt" || format == "l2tp-txt" {
		msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("```\n%s\n```", string(prof.Content)))
		msg.ParseMode = tgbotapi.ModeMarkdown
		b.sendChattableWithMarkdownFallback(chatID, msg)
	}

	doc := tgbotapi.NewDocument(chatID, tgbotapi.FileBytes{
		Name:  filename,
		Bytes: prof.Content,
	})
	if _, err := b.api.Send(doc); err != nil {
		log.Printf("Failed to send profile document to %d: %v", chatID, err)
	}
}

