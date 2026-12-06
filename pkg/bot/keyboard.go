package bot

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"reseller-bot/pkg/backend"
	"reseller-bot/pkg/db"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// TelegramInlineCopyText represents Telegram Bot API CopyTextButton.
type TelegramInlineCopyText struct {
	Text string `json:"text"`
}

// TelegramInlineDisabled represents Telegram Bot API DisabledButton.
type TelegramInlineDisabled struct {
	ShowAlert bool `json:"show_alert,omitempty"`
}

// TelegramInlineKeyboardButton extends Bot API InlineKeyboardButton with modern Bot API
// fields (style, copy_text, icon_custom_emoji_id, disabled) not present in tgbotapi v5.5.1.
type TelegramInlineKeyboardButton struct {
	Text              string                  `json:"text"`
	IconCustomEmojiID string                  `json:"icon_custom_emoji_id,omitempty"`
	Style             string                  `json:"style,omitempty"`
	URL               string                  `json:"url,omitempty"`
	CallbackData      string                  `json:"callback_data,omitempty"`
	CopyText          *TelegramInlineCopyText `json:"copy_text,omitempty"`
	Disabled          *TelegramInlineDisabled `json:"disabled,omitempty"`
}

// TelegramInlineKeyboardMarkup mirrors Telegram Bot API InlineKeyboardMarkup.
type TelegramInlineKeyboardMarkup struct {
	InlineKeyboard [][]TelegramInlineKeyboardButton `json:"inline_keyboard"`
}

// customEditMessageText sends editMessageText with arbitrary ReplyMarkup JSON (including
// Bot API fields like style, copy_text, icon_custom_emoji_id, disabled) and falls back
// to plain text if Markdown parsing fails.
func (b *Bot) editMessageTextWithCustomMarkup(chatID int64, messageID int, text string, parseMode string, markup interface{}) {
	params := tgbotapi.Params{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.Itoa(messageID),
		"text":       text,
	}
	if parseMode != "" {
		params["parse_mode"] = parseMode
	}
	if markup != nil {
		if raw, err := json.Marshal(markup); err == nil {
			params["reply_markup"] = string(raw)
		}
	}
	if _, err := b.api.MakeRequest("editMessageText", params); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "message is not modified") {
			return
		}
		if parseMode != "" {
			delete(params, "parse_mode")
			if _, retryErr := b.api.MakeRequest("editMessageText", params); retryErr == nil {
				return
			}
		}
		// Fallback to sending a new message when the target message cannot be edited (e.g., photo caption or deleted/expired message)
		sendParams := tgbotapi.Params{
			"chat_id": strconv.FormatInt(chatID, 10),
			"text":    text,
		}
		if parseMode != "" {
			sendParams["parse_mode"] = parseMode
		}
		if rm, ok := params["reply_markup"]; ok {
			sendParams["reply_markup"] = rm
		}
		if _, sendErr := b.api.MakeRequest("sendMessage", sendParams); sendErr != nil && parseMode != "" {
			delete(sendParams, "parse_mode")
			_, _ = b.api.MakeRequest("sendMessage", sendParams)
		}
	}
}

func InsufficientBalanceInlineKeyboard() TelegramInlineKeyboardMarkup {
	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("💰 افزایش موجودی", "cb_topup_balance", "success"),
				inlineBtnData("🛒 دسته‌بندی پلان‌ها", "back_to_tags", "primary"),
			},
			{
				inlineBtnData("🏠 منوی اصلی", "cb_main_menu", ""),
			},
		},
	}
}

func (b *Bot) editMessageReplyMarkupCustom(chatID int64, messageID int, markup interface{}) {
	params := tgbotapi.Params{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.Itoa(messageID),
	}
	if markup != nil {
		if raw, err := json.Marshal(markup); err == nil {
			params["reply_markup"] = string(raw)
		}
	}
	_, _ = b.api.MakeRequest("editMessageReplyMarkup", params)
}

func inlineBtnData(text, data, style string) TelegramInlineKeyboardButton {
	return TelegramInlineKeyboardButton{
		Text:         text,
		CallbackData: data,
		Style:        style,
	}
}

func inlineBtnURL(text, link, style string) TelegramInlineKeyboardButton {
	return TelegramInlineKeyboardButton{
		Text:  text,
		URL:   link,
		Style: style,
	}
}

func inlineBtnCopy(text, copyValue, style string) TelegramInlineKeyboardButton {
	return TelegramInlineKeyboardButton{
		Text:     text,
		CopyText: &TelegramInlineCopyText{Text: copyValue},
		Style:    style,
	}
}

func inlineBtnDisabled(text string) TelegramInlineKeyboardButton {
	return TelegramInlineKeyboardButton{
		Text:     text,
		Disabled: &TelegramInlineDisabled{},
	}
}

// TelegramKeyboardButton extends Bot API KeyboardButton with modern Bot API fields
type TelegramKeyboardButton struct {
	Text              string `json:"text"`
	IconCustomEmojiID string `json:"icon_custom_emoji_id,omitempty"`
	Style             string `json:"style,omitempty"`
}

// TelegramReplyKeyboardMarkup mirrors Telegram Bot API ReplyKeyboardMarkup including
// is_persistent, resize_keyboard, one_time_keyboard, and input_field_placeholder.
type TelegramReplyKeyboardMarkup struct {
	Keyboard              [][]TelegramKeyboardButton `json:"keyboard"`
	IsPersistent          bool                       `json:"is_persistent,omitempty"`
	ResizeKeyboard        bool                       `json:"resize_keyboard,omitempty"`
	OneTimeKeyboard       bool                       `json:"one_time_keyboard,omitempty"`
	InputFieldPlaceholder string                     `json:"input_field_placeholder,omitempty"`
}

func MainMenuKeyboard(isAdmin bool) TelegramReplyKeyboardMarkup {
	rows := [][]TelegramKeyboardButton{
		{
			{Text: BtnBuyService},
			{Text: BtnMySubscriptions},
		},
		{
			{Text: BtnAccountInfo},
			{Text: BtnTopUpBalance},
		},
		{
			{Text: BtnContactSupport},
		},
	}

	if isAdmin {
		rows = append(rows, []TelegramKeyboardButton{
			{Text: BtnAdminPanel},
		})
	}

	return TelegramReplyKeyboardMarkup{
		Keyboard:       rows,
		ResizeKeyboard: true,
	}
}

func MainMenuKeyboardFromLayout(isAdmin bool, layout [][]backend.BotMenuButton, trialEnabled bool, opts *backend.BotMenuOptions) TelegramReplyKeyboardMarkup {
	resize := true
	isPersistent := false
	oneTime := false
	placeholder := ""
	if opts != nil {
		resize = opts.ResizeKeyboard
		isPersistent = opts.IsPersistent
		oneTime = opts.OneTimeKeyboard
		placeholder = strings.TrimSpace(opts.InputFieldPlaceholder)
	}

	if len(layout) == 0 {
		rows := [][]TelegramKeyboardButton{
			{
				{Text: BtnBuyService},
				{Text: BtnMySubscriptions},
			},
			{
				{Text: BtnAccountInfo},
				{Text: BtnTopUpBalance},
			},
		}
		if trialEnabled {
			rows = append(rows, []TelegramKeyboardButton{
				{Text: BtnClaimTrial},
				{Text: BtnContactSupport},
			})
		} else {
			rows = append(rows, []TelegramKeyboardButton{
				{Text: BtnContactSupport},
			})
		}
		if isAdmin {
			rows = append(rows, []TelegramKeyboardButton{
				{Text: BtnAdminPanel},
			})
		}
		return TelegramReplyKeyboardMarkup{
			Keyboard:              rows,
			ResizeKeyboard:        resize,
			IsPersistent:          isPersistent,
			OneTimeKeyboard:       oneTime,
			InputFieldPlaceholder: placeholder,
		}
	}

	var rows [][]TelegramKeyboardButton
	for _, r := range layout {
		var row []TelegramKeyboardButton
		for _, btn := range r {
			if !btn.Enabled || strings.TrimSpace(btn.Label) == "" {
				continue
			}
			if btn.Action == "claim_trial" && !trialEnabled {
				continue
			}
			tgBtn := TelegramKeyboardButton{
				Text:              btn.Label,
				Style:             btn.Style,
				IconCustomEmojiID: strings.TrimSpace(btn.IconCustomEmojiID),
			}
			row = append(row, tgBtn)
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return MainMenuKeyboard(isAdmin)
	}
	if isAdmin {
		rows = append(rows, []TelegramKeyboardButton{
			{Text: BtnAdminPanel},
		})
	}
	return TelegramReplyKeyboardMarkup{
		Keyboard:              rows,
		ResizeKeyboard:        resize,
		IsPersistent:          isPersistent,
		OneTimeKeyboard:       oneTime,
		InputFieldPlaceholder: placeholder,
	}
}

func SharePhoneKeyboard() tgbotapi.ReplyKeyboardMarkup {
	return tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButtonContact("📱 ارسال شماره موبایل جهت دریافت تست"),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnBack),
		),
	)
}

func AccountActionsKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🧾 تاریخچه تراکنش‌ها و سفارش‌ها", "user_wallet_history"),
		),
	)
}

func SupportActionsKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("💬 ارسال پیام به پشتیبانی", "user_send_support"),
		),
	)
}

func AdminReplyToUserKeyboard(userChatID int64, ticketID ...int64) tgbotapi.InlineKeyboardMarkup {
	cb := fmt.Sprintf("admin_reply_user_%d", userChatID)
	if len(ticketID) > 0 && ticketID[0] > 0 {
		cb = fmt.Sprintf("admin_reply_user_%d_%d", userChatID, ticketID[0])
	}
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("↩️ پاسخ به کاربر", cb),
		),
	)
}

func AdminMenuKeyboard(isOwner bool) tgbotapi.ReplyKeyboardMarkup {
	return tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminStats),
			tgbotapi.NewKeyboardButton(BtnAdminManageUser),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminCardSettings),
			tgbotapi.NewKeyboardButton(BtnAdminPlansSettings),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminCoupons),
			tgbotapi.NewKeyboardButton(BtnAdminBroadcast),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminWelcomeSettings),
			tgbotapi.NewKeyboardButton(BtnAdminSupportSettings),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminTagSettings),
			tgbotapi.NewKeyboardButton(BtnAdminStaffSettings),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminChannelGate),
			tgbotapi.NewKeyboardButton(BtnAdminQRToggle),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminReminderToggle),
			tgbotapi.NewKeyboardButton(BtnBack),
		),
	)
}

func AdminCouponsInlineKeyboard(coupons []backend.ResellerCouponItem) TelegramInlineKeyboardMarkup {
	var rows [][]TelegramInlineKeyboardButton
	maxItems := len(coupons)
	if maxItems > 15 {
		maxItems = 15
	}
	for i := 0; i < maxItems; i++ {
		c := coupons[i]
		statusIcon := "✅"
		if !c.Enable {
			statusIcon = "🚫"
		}
		discLabel := fmt.Sprintf("%d%%", c.Discount)
		if c.Type == 2 {
			discLabel = fmt.Sprintf("%s ت", FormatMoney(c.Discount))
		}
		usageLabel := fmt.Sprintf("%d", c.UsedCount)
		if c.Count > 0 {
			usageLabel = fmt.Sprintf("%d/%d", c.UsedCount, c.Count)
		}
		rows = append(rows, []TelegramInlineKeyboardButton{
			inlineBtnData(fmt.Sprintf("%s %s (%s | %s)", statusIcon, c.Code, discLabel, usageLabel), "admin_coupon_noop", ""),
			inlineBtnData("🔄", fmt.Sprintf("admin_coupon_toggle_%d", c.ID), "primary"),
			inlineBtnData("❌", fmt.Sprintf("admin_coupon_del_%d", c.ID), "danger"),
		})
	}
	rows = append(rows, []TelegramInlineKeyboardButton{
		inlineBtnData("➕ ساخت کد تخفیف جدید", "admin_coupon_add", "success"),
	})
	return TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
}

func StaffInlineKeyboard(staffList []db.Staff) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, s := range staffList {
		labelBtn := tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf("👤 %s (%d)", s.DisplayName, s.TelegramID),
			"staff_noop",
		)
		delBtn := tgbotapi.NewInlineKeyboardButtonData(
			"❌ حذف",
			fmt.Sprintf("staff_remove_%d", s.TelegramID),
		)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(labelBtn, delBtn))
	}

	addBtn := tgbotapi.NewInlineKeyboardButtonData(
		"➕ افزودن همکار جدید",
		"staff_add",
	)
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(addBtn))

	return tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func ChannelGateInlineKeyboard(channelUsername string) tgbotapi.InlineKeyboardMarkup {
	username := strings.TrimPrefix(channelUsername, "@")
	joinURL := fmt.Sprintf("https://t.me/%s", username)

	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonURL("🔗 عضویت در کانال", joinURL),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ عضو شدم", "check_channel_join"),
		),
	)
}

func AdminWelcomeSettingsKeyboard() tgbotapi.ReplyKeyboardMarkup {
	return tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminEditWelcomeText),
			tgbotapi.NewKeyboardButton(BtnAdminChangeWelcomeImg),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminDelWelcomeImg),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnBack),
		),
	)
}

func AdminSupportSettingsKeyboard() tgbotapi.ReplyKeyboardMarkup {
	return tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminEditSupportText),
			tgbotapi.NewKeyboardButton(BtnAdminChangeSupportImg),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminDelSupportImg),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnBack),
		),
	)
}

func BackKeyboard() tgbotapi.ReplyKeyboardMarkup {
	return tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnBack),
		),
	)
}

func PlansInlineKeyboard(plans []backend.ResellerSubscribePlan, tag string) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, plan := range plans {
		btnData := fmt.Sprintf("plan_detail_%d", plan.ID)
		if tag != "" {
			btnData = fmt.Sprintf("plan_detail_%d_%s", plan.ID, tag)
		}
		btn := tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf("%s - %s تومان", plan.Name, FormatMoney(plan.UnitPrice)),
			btnData,
		)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(btn))
	}

	backBtn := tgbotapi.NewInlineKeyboardButtonData(Tr("fa", "back_to_list"), "back_to_tags")
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(backBtn))

	return tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

func PlanDetailKeyboard(planID int64, tag string) TelegramInlineKeyboardMarkup {
	buyData := fmt.Sprintf("plan_buy_confirm_%d", planID)
	couponData := fmt.Sprintf("plan_coupon_%d", planID)
	backData := "back_to_tags"
	if tag != "" {
		buyData = fmt.Sprintf("plan_buy_confirm_%d_%s", planID, tag)
		couponData = fmt.Sprintf("plan_coupon_%d_%s", planID, tag)
		backData = fmt.Sprintf("select_tag_%s", tag)
	}

	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("✅ خرید اشتراک", buyData, "success"),
				inlineBtnData("🎟️ کد تخفیف", couponData, "primary"),
			},
			{inlineBtnData("🔙 بازگشت", backData, "")},
		},
	}
}

func PurchaseConfirmKeyboard(planID int64, tag string) TelegramInlineKeyboardMarkup {
	cancelData := fmt.Sprintf("plan_detail_%d", planID)
	if tag != "" {
		cancelData = fmt.Sprintf("plan_detail_%d_%s", planID, tag)
	}
	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("✅ بله، خرید", fmt.Sprintf("plan_buy_%d", planID), "success"),
				inlineBtnData("❌ انصراف", cancelData, "danger"),
			},
			{
				inlineBtnData("🔙 بازگشت", cancelData, ""),
			},
		},
	}
}

type TagItem struct {
	Original string
	Display  string
}

func TagsInlineKeyboard(tags []TagItem) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, tag := range tags {
		btn := tgbotapi.NewInlineKeyboardButtonData(
			tag.Display,
			fmt.Sprintf("select_tag_%s", tag.Original),
		)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(btn))
	}
	return tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

func AdminApprovalKeyboard(rechargeRequestID int64) TelegramInlineKeyboardMarkup {
	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("✅ تأیید", fmt.Sprintf("admin_approve_%d", rechargeRequestID), "success"),
				inlineBtnData("❌ رد", fmt.Sprintf("admin_reject_%d", rechargeRequestID), "danger"),
			},
		},
	}
}

func AdminPlansInlineKeyboard(plans []backend.ResellerSubscribePlan) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, plan := range plans {
		eye := "👁️"
		if !plan.Show {
			eye = "🚫"
		}
		labelBtn := tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf("%s %s (%s ت)", eye, plan.Name, FormatMoney(plan.UnitPrice)),
			"admin_plan_noop",
		)
		toggleBtn := tgbotapi.NewInlineKeyboardButtonData(
			"🔄",
			fmt.Sprintf("admin_plan_toggle_%d", plan.ID),
		)
		delBtn := tgbotapi.NewInlineKeyboardButtonData(
			"❌",
			fmt.Sprintf("admin_plan_del_%d", plan.ID),
		)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(labelBtn, toggleBtn, delBtn))
	}

	addBtn := tgbotapi.NewInlineKeyboardButtonData(
		"➕ افزودن پلان جدید",
		"admin_plan_add",
	)
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(addBtn))

	return tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

func AdminPoolsInlineKeyboard(pools []backend.ResellerPoolItem) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, p := range pools {
		if p.Status != 1 {
			continue
		}
		label := fmt.Sprintf("#%d — %s (%s باقی‌مانده)", p.ID, p.PackageName, FormatTraffic(p.Traffic))
		if strings.TrimSpace(p.PackageName) == "" {
			label = fmt.Sprintf("استخر #%d (%s باقی‌مانده)", p.ID, FormatTraffic(p.Traffic))
		}
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(label, fmt.Sprintf("admin_plan_pool_%d", p.ID)),
		))
	}
	return tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func AdminUserActionsKeyboard(userID int64, _ bool) TelegramInlineKeyboardMarkup {
	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("💰 شارژ / کسر موجودی", fmt.Sprintf("admin_user_balance_%d", userID), "primary"),
			},
			{
				inlineBtnData("✅ فعال‌سازی کاربر", fmt.Sprintf("admin_user_toggle_%d_true", userID), "success"),
				inlineBtnData("⛔ مسدودسازی کاربر", fmt.Sprintf("admin_user_toggle_%d_false", userID), "danger"),
			},
		},
	}
}

func AdminBroadcastConfirmKeyboard() TelegramInlineKeyboardMarkup {
	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("✅ ارسال به همه کاربران", "admin_broadcast_confirm", "success"),
				inlineBtnData("❌ لغو", "admin_broadcast_cancel", "danger"),
			},
		},
	}
}

func getSubStatusEmojiAndLabel(item backend.SubscriptionItem, lang string) string {
	nowMs := time.Now().UnixMilli()
	usedTraffic := item.Upload + item.Download
	remTraffic := item.Traffic - usedTraffic
	if remTraffic < 0 {
		remTraffic = 0
	}

	isExpired := (item.ExpireTime > 0 && nowMs >= item.ExpireTime) || remTraffic <= 0
	isWarning := false
	if !isExpired {
		if item.Traffic > 0 && remTraffic <= item.Traffic/10 {
			isWarning = true
		}
		if item.ExpireTime > 0 && (item.ExpireTime-nowMs) <= 3*24*3600*1000 {
			isWarning = true
		}
	}

	if isExpired {
		return fmt.Sprintf("🔴 %s — %s", item.GetName(), Tr(lang, "sub_status_expired"))
	}
	if isWarning {
		remStr := Tr(lang, "remaining_traffic", FormatTraffic(remTraffic))
		return fmt.Sprintf("🟠 %s — %s", item.GetName(), remStr)
	}
	remStr := Tr(lang, "remaining_traffic", FormatTraffic(remTraffic))
	return fmt.Sprintf("🟢 %s — %s", item.GetName(), remStr)
}

func SubscriptionsListKeyboard(items []backend.SubscriptionItem, page int, totalPages int, lang string) TelegramInlineKeyboardMarkup {
	var rows [][]TelegramInlineKeyboardButton
	for _, item := range items {
		label := getSubStatusEmojiAndLabel(item, lang)
		rows = append(rows, []TelegramInlineKeyboardButton{
			inlineBtnData(label, fmt.Sprintf("sub_detail_%d_%d", item.ID, page), ""),
		})
	}

	if totalPages > 1 {
		prevBtn := inlineBtnDisabled("⛔")
		if page > 1 {
			prevBtn = inlineBtnData("◀️", fmt.Sprintf("subs_page_%d", page-1), "primary")
		}

		pageBtn := inlineBtnDisabled(fmt.Sprintf("صفحه %d/%d", page, totalPages))

		nextBtn := inlineBtnDisabled("⛔")
		if page < totalPages {
			nextBtn = inlineBtnData("▶️", fmt.Sprintf("subs_page_%d", page+1), "primary")
		}

		rows = append(rows, []TelegramInlineKeyboardButton{prevBtn, pageBtn, nextBtn})
	}

	return TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
}

func SubscriptionDetailKeyboard(subID int64, hasOpenVPN, hasWireGuard bool, page int) *TelegramInlineKeyboardMarkup {
	var rows [][]TelegramInlineKeyboardButton
	var protoRow []TelegramInlineKeyboardButton

	backPage := page
	if backPage < 1 {
		backPage = 1
	}

	if hasOpenVPN {
		protoRow = append(protoRow, inlineBtnData("📥 OpenVPN", fmt.Sprintf("dl_ovpn_%d_%d", subID, backPage), ""))
	}
	if hasWireGuard {
		protoRow = append(protoRow, inlineBtnData("📥 WireGuard", fmt.Sprintf("dl_wg_%d_%d", subID, backPage), ""))
	}

	if len(protoRow) > 0 {
		rows = append(rows, protoRow)
	}

	rows = append(rows, []TelegramInlineKeyboardButton{
		inlineBtnData(Tr("fa", "back_to_list"), fmt.Sprintf("subs_page_%d", backPage), ""),
	})

	return &TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
}

func SubscriptionDetailKeyboardWithActions(subID int64, hasOpenVPN, hasWireGuard bool, page int, statusURL string, copySubLink ...string) *TelegramInlineKeyboardMarkup {
	var rows [][]TelegramInlineKeyboardButton

	backPage := page
	if backPage < 1 {
		backPage = 1
	}

	var topRow []TelegramInlineKeyboardButton
	if len(copySubLink) > 0 && strings.TrimSpace(copySubLink[0]) != "" && len(copySubLink[0]) <= 256 {
		topRow = append(topRow, inlineBtnCopy("📋 کپی لینک اشتراک", strings.TrimSpace(copySubLink[0]), "success"))
	}
	if strings.TrimSpace(statusURL) != "" {
		topRow = append(topRow, inlineBtnURL("🌐 صفحه وضعیت و کد QR", statusURL, "primary"))
	}
	if len(topRow) > 0 {
		rows = append(rows, topRow)
	}

	rows = append(rows, []TelegramInlineKeyboardButton{
		inlineBtnData("📱 دستگاه‌ها و سرورها", fmt.Sprintf("sub_conns_%d_%d", subID, backPage), ""),
		inlineBtnData("📊 مصرف ۷ روزه", fmt.Sprintf("sub_traffic_%d_%d", subID, backPage), ""),
		inlineBtnData("📲 دانلود برنامه", fmt.Sprintf("sub_apps_%d_%d", subID, backPage), ""),
	})

	rows = append(rows, []TelegramInlineKeyboardButton{
		inlineBtnData("🔄 تمدید", fmt.Sprintf("sub_renew_confirm_%d_%d", subID, backPage), "primary"),
		inlineBtnData("➕ حجم اضافه", fmt.Sprintf("sub_addtraffic_confirm_%d_%d", subID, backPage), ""),
		inlineBtnData("✏️ تغییر نام", fmt.Sprintf("sub_rename_%d_%d", subID, backPage), ""),
		inlineBtnData("🔑 تغییر لینک", fmt.Sprintf("sub_reset_confirm_%d_%d", subID, backPage), "danger"),
	})

	var protoRow []TelegramInlineKeyboardButton
	if hasOpenVPN {
		protoRow = append(protoRow, inlineBtnData("📥 OpenVPN", fmt.Sprintf("dl_ovpn_%d_%d", subID, backPage), ""))
	}
	if hasWireGuard {
		protoRow = append(protoRow, inlineBtnData("📥 WireGuard / AWG", fmt.Sprintf("dl_wg_%d_%d", subID, backPage), ""))
	}
	if len(protoRow) > 0 {
		rows = append(rows, protoRow)
	}

	rows = append(rows, []TelegramInlineKeyboardButton{
		inlineBtnData(Tr("fa", "back_to_list"), fmt.Sprintf("subs_page_%d", backPage), ""),
	})

	return &TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
}

// MainMenuInlineKeyboardFromLayout builds a "glass" inline keyboard attached to the welcome
// message so users can tap buttons directly on the message bubble.
func MainMenuInlineKeyboardFromLayout(isAdmin bool, layout [][]backend.BotMenuButton, trialEnabled bool) TelegramInlineKeyboardMarkup {
	var rows [][]TelegramInlineKeyboardButton
	if len(layout) == 0 {
		layout = [][]backend.BotMenuButton{
			{
				{Action: "buy_service", Label: BtnBuyService, Enabled: true},
				{Action: "my_subscriptions", Label: BtnMySubscriptions, Enabled: true},
			},
			{
				{Action: "account_info", Label: BtnAccountInfo, Enabled: true},
				{Action: "top_up_balance", Label: BtnTopUpBalance, Enabled: true},
			},
		}
		if trialEnabled {
			layout = append(layout, []backend.BotMenuButton{
				{Action: "claim_trial", Label: BtnClaimTrial, Enabled: true},
				{Action: "contact_support", Label: BtnContactSupport, Enabled: true},
			})
		} else {
			layout = append(layout, []backend.BotMenuButton{
				{Action: "contact_support", Label: BtnContactSupport, Enabled: true},
			})
		}
	}

	for rIdx, r := range layout {
		var row []TelegramInlineKeyboardButton
		for cIdx, btn := range r {
			if !btn.Enabled || strings.TrimSpace(btn.Label) == "" {
				continue
			}
			if btn.Action == "claim_trial" && !trialEnabled {
				continue
			}
			if btn.Action == "custom_text" && strings.TrimSpace(btn.URL) != "" && strings.TrimSpace(btn.Text) == "" {
				row = append(row, TelegramInlineKeyboardButton{
					Text:              btn.Label,
					URL:               strings.TrimSpace(btn.URL),
					Style:             btn.Style,
					IconCustomEmojiID: strings.TrimSpace(btn.IconCustomEmojiID),
				})
				continue
			}
			row = append(row, TelegramInlineKeyboardButton{
				Text:              btn.Label,
				CallbackData:      fmt.Sprintf("menu_btn_%d_%d", rIdx, cIdx),
				Style:             btn.Style,
				IconCustomEmojiID: strings.TrimSpace(btn.IconCustomEmojiID),
			})
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}

	if isAdmin {
		rows = append(rows, []TelegramInlineKeyboardButton{
			{
				Text:         BtnAdminPanel,
				CallbackData: "menu_admin_panel",
				Style:        "primary",
			},
		})
	}

	return TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
}

func CustomReplyInlineKeyboard(label string, link string, style string) *TelegramInlineKeyboardMarkup {
	trimmedLink := strings.TrimSpace(link)
	if trimmedLink == "" {
		return nil
	}
	btnText := strings.TrimSpace(label)
	if btnText == "" {
		btnText = "🔗 باز کردن لینک"
	}
	return &TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{inlineBtnURL(btnText, trimmedLink, style)},
		},
	}
}

func AppOSPickerKeyboard(subID int64, page int) tgbotapi.InlineKeyboardMarkup {
	if page < 1 {
		page = 1
	}
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🤖 Android", fmt.Sprintf("sub_apps_os_%d_%d_android", subID, page)),
			tgbotapi.NewInlineKeyboardButtonData("🍎 iOS", fmt.Sprintf("sub_apps_os_%d_%d_ios", subID, page)),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🪟 Windows", fmt.Sprintf("sub_apps_os_%d_%d_windows", subID, page)),
			tgbotapi.NewInlineKeyboardButtonData("💻 macOS", fmt.Sprintf("sub_apps_os_%d_%d_mac", subID, page)),
			tgbotapi.NewInlineKeyboardButtonData("🐧 Linux", fmt.Sprintf("sub_apps_os_%d_%d_linux", subID, page)),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔙 بازگشت", fmt.Sprintf("sub_detail_%d_%d", subID, page)),
		),
	)
}

func SubscriptionActionConfirmKeyboard(actionPrefix string, subID int64, page int) TelegramInlineKeyboardMarkup {
	if page < 1 {
		page = 1
	}
	confirmStyle := "success"
	if actionPrefix == "sub_reset" {
		confirmStyle = "danger"
	}
	return TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				inlineBtnData("✅ تایید", fmt.Sprintf("%s_exec_%d_%d", actionPrefix, subID, page), confirmStyle),
				inlineBtnData("❌ انصراف", fmt.Sprintf("sub_detail_%d_%d", subID, page), "danger"),
			},
		},
	}
}

func SubscriptionDetailKeyboardWithProtocols(subID int64, ps ProtocolSupport, page int, statusURL string, copySubLink ...string) *TelegramInlineKeyboardMarkup {
	kb := SubscriptionDetailKeyboardWithActions(subID, ps.HasOpenVPN, ps.HasWireGuard, page, statusURL, copySubLink...)
	backPage := page
	if backPage < 1 {
		backPage = 1
	}

	var nativeRow []TelegramInlineKeyboardButton
	if ps.HasIKEv2 {
		nativeRow = append(nativeRow, inlineBtnData("📥 IKEv2", fmt.Sprintf("dl_ikev2_%d_%d", subID, backPage), ""))
	}
	if ps.HasL2TP {
		nativeRow = append(nativeRow, inlineBtnData("📥 L2TP", fmt.Sprintf("dl_l2tp_%d_%d", subID, backPage), ""))
	}
	if ps.HasSSH {
		nativeRow = append(nativeRow, inlineBtnData("🔑 SSH", fmt.Sprintf("dl_ssh_%d_%d", subID, backPage), ""))
	}
	if len(nativeRow) > 0 && len(kb.InlineKeyboard) > 0 {
		insertAt := len(kb.InlineKeyboard) - 1
		updated := make([][]TelegramInlineKeyboardButton, 0, len(kb.InlineKeyboard)+1)
		updated = append(updated, kb.InlineKeyboard[:insertAt]...)
		updated = append(updated, nativeRow)
		updated = append(updated, kb.InlineKeyboard[insertAt:]...)
		kb.InlineKeyboard = updated
	}
	return kb
}

func NodePickerKeyboard(subID int64, protocol string, nodes []backend.DownloadNode, page int) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	prefix := "dl_ovpn"
	switch protocol {
	case "wireguard":
		prefix = "dl_wg"
	case "ikev2":
		prefix = "dl_ikev2"
	case "l2tp":
		prefix = "dl_l2tp"
	case "ssh", "ssh-txt":
		prefix = "dl_ssh"
	}
	backPage := page
	if backPage < 1 {
		backPage = 1
	}
	for _, n := range nodes {
		cbData := fmt.Sprintf("%s_%d_%d_%d", prefix, subID, n.NodeID, backPage)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(n.Name, cbData),
		))
	}
	backBtn := tgbotapi.NewInlineKeyboardButtonData("🔙 بازگشت", fmt.Sprintf("sub_detail_%d_%d", subID, backPage))
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(backBtn))

	return tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func NativeFormatPickerKeyboard(subID, nodeID int64, protocol string, page int) TelegramInlineKeyboardMarkup {
	if page < 1 {
		page = 1
	}
	var rows [][]TelegramInlineKeyboardButton
	switch protocol {
	case "ikev2":
		rows = append(rows,
			[]TelegramInlineKeyboardButton{
				inlineBtnData("🍎 iOS / macOS (.mobileconfig)", fmt.Sprintf("cfg:%d:%d:ikev2", subID, nodeID), "primary"),
			},
			[]TelegramInlineKeyboardButton{
				inlineBtnData("🤖 Android strongSwan (.sswan)", fmt.Sprintf("cfg:%d:%d:sswan", subID, nodeID), ""),
				inlineBtnData("🪟 Windows (.ps1)", fmt.Sprintf("cfg:%d:%d:ps1", subID, nodeID), ""),
			},
		)
	case "l2tp":
		rows = append(rows,
			[]TelegramInlineKeyboardButton{
				inlineBtnData("🍎 iOS / macOS (.mobileconfig)", fmt.Sprintf("cfg:%d:%d:l2tp", subID, nodeID), "primary"),
				inlineBtnData("📝 اطلاعات متنی (.txt)", fmt.Sprintf("cfg:%d:%d:l2tp-txt", subID, nodeID), ""),
			},
		)
	}
	rows = append(rows, []TelegramInlineKeyboardButton{
		inlineBtnData("🔙 بازگشت", fmt.Sprintf("sub_detail_%d_%d", subID, page), ""),
	})
	return TelegramInlineKeyboardMarkup{InlineKeyboard: rows}
}

func FormatsInlineKeyboard(subID, nodeID int64, formats []string) tgbotapi.InlineKeyboardMarkup {
	var row []tgbotapi.InlineKeyboardButton
	for _, fmtStr := range formats {
		btn := tgbotapi.NewInlineKeyboardButtonData(
			fmtStr,
			fmt.Sprintf("cfg:%d:%d:%s", subID, nodeID, fmtStr),
		)
		row = append(row, btn)
	}
	return tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{row},
	}
}


func AdminTagsInlineKeyboard(tags []TagItem) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, tag := range tags {
		btn := tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf("✏️ %s ➔ %s", tag.Original, tag.Display),
			fmt.Sprintf("admin_tag_edit_%s", tag.Original),
		)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(btn))
	}
	return tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

func PaymentMethodSelectionKeyboard(methods []backend.PaymentMethodItem) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, m := range methods {
		if !m.Enable {
			continue
		}
		var icon string
		switch m.Platform {
		case "CardToCard":
			icon = "💳 "
		case "Tronado":
			icon = "⚡ "
		case "NOWPayments":
			icon = "🪙 "
		case "Stripe":
			icon = "🌐 "
		case "Heleket":
			icon = "💠 "
		case "PayPing":
			icon = "🔹 "
		case "EPay":
			icon = "💰 "
		default:
			icon = "💵 "
		}
		name := m.Name
		if name == "" {
			name = m.Platform
		}
		btnText := fmt.Sprintf("%s%s", icon, name)
		var cbData string
		if m.Platform == "CardToCard" {
			cbData = fmt.Sprintf("topup_c2c_%d", m.ID)
		} else {
			cbData = fmt.Sprintf("topup_gw_%d", m.ID)
		}
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(btnText, cbData),
		))
	}
	return tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

