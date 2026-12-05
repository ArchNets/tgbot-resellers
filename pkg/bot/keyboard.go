package bot

import (
	"fmt"
	"strings"
	"time"

	"reseller-bot/pkg/backend"
	"reseller-bot/pkg/db"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// TelegramKeyboardButton extends Bot API KeyboardButton with modern Bot API fields
// (style, icon_custom_emoji_id) not yet present in tgbotapi v5.5.1.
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

func AdminReplyToUserKeyboard(userChatID int64) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("↩️ پاسخ به کاربر", fmt.Sprintf("admin_reply_user_%d", userChatID)),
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
			tgbotapi.NewKeyboardButton(BtnAdminWelcomeSettings),
			tgbotapi.NewKeyboardButton(BtnAdminSupportSettings),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminTagSettings),
			tgbotapi.NewKeyboardButton(BtnAdminBroadcast),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminStaffSettings),
			tgbotapi.NewKeyboardButton(BtnAdminChannelGate),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnAdminQRToggle),
			tgbotapi.NewKeyboardButton(BtnAdminReminderToggle),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(BtnBack),
		),
	)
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

func PlanDetailKeyboard(planID int64, tag string) tgbotapi.InlineKeyboardMarkup {
	buyData := fmt.Sprintf("plan_buy_confirm_%d", planID)
	backData := "back_to_tags"
	if tag != "" {
		buyData = fmt.Sprintf("plan_buy_confirm_%d_%s", planID, tag)
		backData = fmt.Sprintf("select_tag_%s", tag)
	}

	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ خرید اشتراک", buyData),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔙 بازگشت", backData),
		),
	)
}

func PurchaseConfirmKeyboard(planID int64, tag string) tgbotapi.InlineKeyboardMarkup {
	cancelData := fmt.Sprintf("plan_detail_%d", planID)
	if tag != "" {
		cancelData = fmt.Sprintf("plan_detail_%d_%s", planID, tag)
	}
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ بله، خرید", fmt.Sprintf("plan_buy_%d", planID)),
			tgbotapi.NewInlineKeyboardButtonData("❌ انصراف", cancelData),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔙 بازگشت", cancelData),
		),
	)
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

func AdminApprovalKeyboard(rechargeRequestID int64) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ تأیید", fmt.Sprintf("admin_approve_%d", rechargeRequestID)),
			tgbotapi.NewInlineKeyboardButtonData("❌ رد", fmt.Sprintf("admin_reject_%d", rechargeRequestID)),
		),
	)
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

func AdminUserActionsKeyboard(userID int64, _ bool) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("💰 شارژ / کسر موجودی", fmt.Sprintf("admin_user_balance_%d", userID)),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ فعال‌سازی کاربر", fmt.Sprintf("admin_user_toggle_%d_true", userID)),
			tgbotapi.NewInlineKeyboardButtonData("⛔ مسدودسازی کاربر", fmt.Sprintf("admin_user_toggle_%d_false", userID)),
		),
	)
}

func AdminBroadcastConfirmKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ ارسال به همه کاربران", "admin_broadcast_confirm"),
			tgbotapi.NewInlineKeyboardButtonData("❌ لغو", "admin_broadcast_cancel"),
		),
	)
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

func SubscriptionsListKeyboard(items []backend.SubscriptionItem, page int, totalPages int, lang string) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, item := range items {
		label := getSubStatusEmojiAndLabel(item, lang)
		btn := tgbotapi.NewInlineKeyboardButtonData(label, fmt.Sprintf("sub_detail_%d_%d", item.ID, page))
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(btn))
	}

	if totalPages > 1 {
		var navRow []tgbotapi.InlineKeyboardButton

		prevBtn := tgbotapi.NewInlineKeyboardButtonData("⛔", "subs_noop")
		if page > 1 {
			prevBtn = tgbotapi.NewInlineKeyboardButtonData("◀️", fmt.Sprintf("subs_page_%d", page-1))
		}

		pageBtn := tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("صفحه %d/%d", page, totalPages), "subs_noop")

		nextBtn := tgbotapi.NewInlineKeyboardButtonData("⛔", "subs_noop")
		if page < totalPages {
			nextBtn = tgbotapi.NewInlineKeyboardButtonData("▶️", fmt.Sprintf("subs_page_%d", page+1))
		}

		navRow = append(navRow, prevBtn, pageBtn, nextBtn)
		rows = append(rows, navRow)
	}

	return tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func SubscriptionDetailKeyboard(subID int64, hasOpenVPN, hasWireGuard bool, page int) *tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	var protoRow []tgbotapi.InlineKeyboardButton

	backPage := page
	if backPage < 1 {
		backPage = 1
	}

	if hasOpenVPN {
		protoRow = append(protoRow, tgbotapi.NewInlineKeyboardButtonData("📥 OpenVPN", fmt.Sprintf("dl_ovpn_%d_%d", subID, backPage)))
	}
	if hasWireGuard {
		protoRow = append(protoRow, tgbotapi.NewInlineKeyboardButtonData("📥 WireGuard", fmt.Sprintf("dl_wg_%d_%d", subID, backPage)))
	}

	if len(protoRow) > 0 {
		rows = append(rows, protoRow)
	}

	backBtn := tgbotapi.NewInlineKeyboardButtonData(Tr("fa", "back_to_list"), fmt.Sprintf("subs_page_%d", backPage))
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(backBtn))

	return &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func SubscriptionDetailKeyboardWithActions(subID int64, hasOpenVPN, hasWireGuard bool, page int, statusURL string) *tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton

	backPage := page
	if backPage < 1 {
		backPage = 1
	}

	if strings.TrimSpace(statusURL) != "" {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonURL("🌐 صفحه وضعیت و کد QR", statusURL),
		))
	}

	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("📱 دستگاه‌ها و سرورها", fmt.Sprintf("sub_conns_%d_%d", subID, backPage)),
		tgbotapi.NewInlineKeyboardButtonData("📊 مصرف ۷ روزه", fmt.Sprintf("sub_traffic_%d_%d", subID, backPage)),
		tgbotapi.NewInlineKeyboardButtonData("📲 دانلود برنامه", fmt.Sprintf("sub_apps_%d_%d", subID, backPage)),
	))

	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("🔄 تمدید", fmt.Sprintf("sub_renew_confirm_%d_%d", subID, backPage)),
		tgbotapi.NewInlineKeyboardButtonData("➕ حجم اضافه", fmt.Sprintf("sub_addtraffic_confirm_%d_%d", subID, backPage)),
		tgbotapi.NewInlineKeyboardButtonData("✏️ تغییر نام", fmt.Sprintf("sub_rename_%d_%d", subID, backPage)),
		tgbotapi.NewInlineKeyboardButtonData("🔑 تغییر لینک", fmt.Sprintf("sub_reset_confirm_%d_%d", subID, backPage)),
	))

	var protoRow []tgbotapi.InlineKeyboardButton
	if hasOpenVPN {
		protoRow = append(protoRow, tgbotapi.NewInlineKeyboardButtonData("📥 OpenVPN", fmt.Sprintf("dl_ovpn_%d_%d", subID, backPage)))
	}
	if hasWireGuard {
		protoRow = append(protoRow, tgbotapi.NewInlineKeyboardButtonData("📥 WireGuard / AWG", fmt.Sprintf("dl_wg_%d_%d", subID, backPage)))
	}
	if len(protoRow) > 0 {
		rows = append(rows, protoRow)
	}

	backBtn := tgbotapi.NewInlineKeyboardButtonData(Tr("fa", "back_to_list"), fmt.Sprintf("subs_page_%d", backPage))
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(backBtn))

	return &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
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

func SubscriptionActionConfirmKeyboard(actionPrefix string, subID int64, page int) tgbotapi.InlineKeyboardMarkup {
	if page < 1 {
		page = 1
	}
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ تایید", fmt.Sprintf("%s_exec_%d_%d", actionPrefix, subID, page)),
			tgbotapi.NewInlineKeyboardButtonData("❌ انصراف", fmt.Sprintf("sub_detail_%d_%d", subID, page)),
		),
	)
}

func NodePickerKeyboard(subID int64, protocol string, nodes []backend.DownloadNode, page int) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	prefix := "dl_ovpn"
	if protocol == "wireguard" {
		prefix = "dl_wg"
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

