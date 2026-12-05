package backend

type UserRegisterRequest struct {
	TelegramID   int64  `json:"telegram_id"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	Username     string `json:"username"`
	LanguageCode string `json:"language_code"`
	BotID        int64  `json:"bot_id,omitempty"`
}

type UserRegisterResponse struct {
	UserID          int64  `json:"user_id"`
	Balance         int64  `json:"balance"`
	ResellerBalance int64  `json:"reseller_balance"`
	Lang            string `json:"lang"`
	CreatedNew      bool   `json:"created_new"`
}

type BalanceUpdateRequest struct {
	UserID int64  `json:"user_id"`
	Amount int64  `json:"amount"`
	Reason string `json:"reason"`
}

type BalanceLog struct {
	UserID    int64 `json:"user_id"`
	Amount    int64 `json:"amount"`
	Type      int   `json:"type"`
	Balance   int64 `json:"balance"`
	Timestamp int64 `json:"timestamp"`
}

type BalanceLogsResponse struct {
	Total int          `json:"total"`
	List  []BalanceLog `json:"list"`
}

type SubscribeRequest struct {
	UserID            int64  `json:"user_id"`
	SubscribeID       int    `json:"subscribe_id"`
	CustomName        string `json:"custom_name,omitempty"`
	ExpiredAt         int64  `json:"expired_at,omitempty"`
	ChargeFromBalance bool   `json:"charge_from_balance"`
}

type SubscribeResponse struct {
	UserSubscribeID int64 `json:"user_subscribe_id"`
}

type SubscriptionPlan struct {
	Name                   string   `json:"name"`
	DeviceLimit            int      `json:"device_limit"`
	SpeedLimit             int64    `json:"speed_limit"`
	NodeTags               []string `json:"node_tags"`
	BotID                  int64    `json:"bot_id,omitempty"`
	ResellerSubscriptionID int64    `json:"reseller_subscription_id,omitempty"`
}

type SubscriptionItem struct {
	ID                     int64            `json:"id"`
	SubscribeID            int64            `json:"subscribe_id"`
	CustomName             string           `json:"custom_name"`
	Token                  string           `json:"token"`
	Short                  string           `json:"short"`
	Status                 int              `json:"status"`
	Traffic                int64            `json:"traffic"`
	Upload                 int64            `json:"upload"`
	Download               int64            `json:"download"`
	StartTime              int64            `json:"start_time"`
	ExpireTime             int64            `json:"expire_time"`
	OnlineCount            int              `json:"online_count"`
	ResellerSubscriptionID int64            `json:"reseller_subscription_id,omitempty"`
	Subscribe              SubscriptionPlan `json:"subscribe"`
}

func (s *SubscriptionItem) GetName() string {
	if s.CustomName != "" {
		return s.CustomName
	}
	return s.Subscribe.Name
}

type SubscriptionListResponse struct {
	Total int                `json:"total"`
	List  []SubscriptionItem `json:"list"`
}

type ResellerDiscount struct {
	Quantity int   `json:"quantity"`
	Discount float64 `json:"discount"`
}

type ResellerSubscribePlan struct {
	ID                     int64              `json:"id"`
	Name                   string             `json:"name"`
	Language               string             `json:"language"`
	Description            string             `json:"description"`
	UnitPrice              int64              `json:"unit_price"`
	UnitTime               string             `json:"unit_time"`
	Discount               []ResellerDiscount `json:"discount"`
	Traffic                int64              `json:"traffic"`
	SpeedLimit             int64              `json:"speed_limit"`
	DeviceLimit            int64              `json:"device_limit"`
	Nodes                  []int64            `json:"nodes"`
	NodeTags               []string           `json:"node_tags"`
	Show                   bool               `json:"show"`
	Sell                   bool               `json:"sell"`
	Sort                   int                `json:"sort"`
	ResellerSubscriptionID int64              `json:"reseller_subscription_id"`
	BotID                  int64              `json:"bot_id,omitempty"`
	CreatedTime            int64              `json:"created_at"`
	UpdatedTime            int64              `json:"updated_at"`
}

type GetResellerSubscribeListResponse struct {
	Total int                     `json:"total"`
	List  []ResellerSubscribePlan `json:"list"`
}

type CreateResellerSubscribeRequest struct {
	Name                   string             `json:"name"`
	Language               string             `json:"language,omitempty"`
	Description            string             `json:"description,omitempty"`
	UnitPrice              int64              `json:"unit_price"`
	UnitTime               string             `json:"unit_time"`
	Discount               []ResellerDiscount `json:"discount,omitempty"`
	Traffic                int64              `json:"traffic"`
	SpeedLimit             int64              `json:"speed_limit"`
	DeviceLimit            int64              `json:"device_limit"`
	Nodes                  []int64            `json:"nodes,omitempty"`
	ResellerSubscriptionID int64              `json:"reseller_subscription_id"`
	BotID                  int64              `json:"bot_id,omitempty"`
	Show                   bool               `json:"show"`
	Sell                   bool               `json:"sell"`
}

type UpdateResellerSubscribeRequest struct {
	ID                     int64              `json:"id"`
	Name                   string             `json:"name"`
	Language               string             `json:"language,omitempty"`
	Description            string             `json:"description,omitempty"`
	UnitPrice              int64              `json:"unit_price"`
	UnitTime               string             `json:"unit_time"`
	Discount               []ResellerDiscount `json:"discount,omitempty"`
	Traffic                int64              `json:"traffic"`
	SpeedLimit             int64              `json:"speed_limit"`
	DeviceLimit            int64              `json:"device_limit"`
	Nodes                  []int64            `json:"nodes,omitempty"`
	ResellerSubscriptionID int64              `json:"reseller_subscription_id"`
	BotID                  int64              `json:"bot_id,omitempty"`
	Show                   bool               `json:"show"`
	Sell                   bool               `json:"sell"`
}

type DeleteResellerSubscribeRequest struct {
	ID int64 `json:"id"`
}

type AdminPaymentCard struct {
	CardNumber   string `json:"card_number"`
	CardOwner    string `json:"card_owner"`
	BankName     string `json:"bank_name"`
	Instructions string `json:"instructions"`
}

type ResellerPaymentCard struct {
	CardNumber   string `json:"card_number"`
	CardOwner    string `json:"card_owner"`
	BankName     string `json:"bank_name"`
	Enabled      bool   `json:"enabled"`
	Instructions string `json:"instructions"`
}

type DownloadNode struct {
	NodeID   int64    `json:"node_id"`
	Name     string   `json:"name"`
	Protocol string   `json:"protocol"`
	Formats  []string `json:"formats"`
}

type DownloadNodesResponse struct {
	List []DownloadNode `json:"list"`
}

type ProfileResponse struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Content     string `json:"content"`
}

type Profile struct {
	Filename    string
	ContentType string
	Content     []byte
}

type PaymentCard struct {
	CardNumber   string `json:"card_number"`
	CardOwner    string `json:"card_owner"`
	BankName     string `json:"bank_name"`
	Enabled      bool   `json:"enabled"`
	Instructions string `json:"instructions"`
	BotID        int64  `json:"bot_id,omitempty"`
}

type CreateRechargeRequest struct {
	Tier           string `json:"tier"`
	CustomerUserID int64  `json:"customer_user_id"`
	BotID          int64  `json:"bot_id,omitempty"`
	Amount         int64  `json:"amount"`
	Currency       string `json:"currency"`
	ReceiptType    string `json:"receipt_type"`
	ReceiptData    string `json:"receipt_data"`
	Note           string `json:"note,omitempty"`
	Source         string `json:"source"`
}

type RechargeOrder struct {
	ID               int64  `json:"id"`
	OrderNo          string `json:"order_no"`
	Tier             string `json:"tier"`
	CustomerUserID   int64  `json:"customer_user_id"`
	BotID            int64  `json:"bot_id,omitempty"`
	AmountUSDCents   int64  `json:"amount_usd_cents"`
	OriginalAmount   int64  `json:"original_amount"`
	OriginalCurrency string `json:"original_currency"`
	Status           string `json:"status"`
	Note             string `json:"note"`
	Source           string `json:"source"`
	ReviewedAt       int64  `json:"reviewed_at"`
	RejectReason     string `json:"reject_reason"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

type RechargeListResponse struct {
	List  []RechargeOrder `json:"list"`
	Total int             `json:"total"`
}

type RechargeReceiptResponse struct {
	ReceiptType string `json:"receipt_type"`
	ReceiptData string `json:"receipt_data"`
}

type RechargeReviewRequest struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

type GetResellerExchangeRateResponse struct {
	UsdToIrt float64 `json:"usd_to_irt"`
}

type SiteConfigData struct {
	Subscribe struct {
		SubscribeDomain string `json:"subscribe_domain"`
		ResellerDomain  string `json:"reseller_domain,omitempty"`
		SubscribePath   string `json:"subscribe_path"`
		PanDomain       bool   `json:"pan_domain"`
	} `json:"subscribe"`
	Site struct {
		Host string `json:"host"`
	} `json:"site"`
}

type BotStaffItem struct {
	TelegramID  int64  `json:"telegram_id"`
	DisplayName string `json:"display_name"`
	AddedAt     int64  `json:"added_at"`
}

type BotConfig struct {
	BotID                    int64             `json:"bot_id"`
	WelcomeText              string            `json:"welcome_text"`
	WelcomeImage             string            `json:"welcome_image"`
	SupportText              string            `json:"support_text"`
	SupportImage             string            `json:"support_image"`
	RequiredChannel          string            `json:"required_channel"`
	QREnabled                bool              `json:"qr_enabled"`
	RemindersEnabled         bool              `json:"reminders_enabled"`
	TagMappings              map[string]string `json:"tag_mappings"`
	StaffList                []BotStaffItem    `json:"staff_list"`
	EffectiveSubscribeDomain string            `json:"effective_subscribe_domain,omitempty"`
	SubscribePath            string            `json:"subscribe_path,omitempty"`
	MaxTopupIrt              int64             `json:"max_topup_irt,omitempty"`
}

type BotConfigUpdate struct {
	BotID            *int64            `json:"bot_id,omitempty"`
	WelcomeText      *string           `json:"welcome_text,omitempty"`
	WelcomeImage     *string           `json:"welcome_image,omitempty"`
	SupportText      *string           `json:"support_text,omitempty"`
	SupportImage     *string           `json:"support_image,omitempty"`
	RequiredChannel  *string           `json:"required_channel,omitempty"`
	QREnabled        *bool             `json:"qr_enabled,omitempty"`
	RemindersEnabled *bool             `json:"reminders_enabled,omitempty"`
	TagMappings      map[string]string `json:"tag_mappings,omitempty"`
	StaffList        []BotStaffItem    `json:"staff_list,omitempty"`
}

type BotUserItem struct {
	TelegramID int64 `json:"telegram_id"`
	UserID     int64 `json:"user_id"`
	CreatedAt  int64 `json:"created_at"`
}

type GetBotUsersResponse struct {
	List []BotUserItem `json:"list"`
}

type PaymentMethodItem struct {
	ID          int64                  `json:"id"`
	Name        string                 `json:"name"`
	Platform    string                 `json:"platform"`
	Description string                 `json:"description"`
	Icon        string                 `json:"icon"`
	Domain      string                 `json:"domain"`
	Config      map[string]interface{} `json:"config"`
	FeeMode     uint                   `json:"fee_mode"`
	FeePercent  int64                  `json:"fee_percent"`
	FeeAmount   int64                  `json:"fee_amount"`
	Enable      bool                   `json:"enable"`
	Sort        int                    `json:"sort"`
}

type PaymentMethodListResponse struct {
	Total int64               `json:"total"`
	List  []PaymentMethodItem `json:"list"`
}

type CustomerCheckoutRequest struct {
	UserID    int64  `json:"user_id"`
	PaymentID int64  `json:"payment_id"`
	Amount    int64  `json:"amount"`
	ReturnURL string `json:"return_url,omitempty"`
}

type CustomerCheckoutResponse struct {
	OrderNo     string `json:"order_no"`
	CheckoutURL string `json:"checkout_url"`
	Platform    string `json:"platform"`
}

type ResellerDashboardResponse struct {
	TrafficRemaining int64  `json:"traffic_remaining"`
	TrafficTotal     int64  `json:"traffic_total"`
	TrafficUsed      int64  `json:"traffic_used"`
	UserCount        int64  `json:"user_count"`
	UserLimit        int64  `json:"user_limit"`
	ExpireAt         int64  `json:"expire_at"`
	ActiveClients    int64  `json:"active_clients"`
	OnlineUsers      int64  `json:"online_users"`
	ApiKey           string `json:"api_key"`
}

type ResellerPoolItem struct {
	ID           int64  `json:"id"`
	PackageID    int64  `json:"package_id"`
	PackageName  string `json:"package_name,omitempty"`
	Traffic      int64  `json:"traffic"`
	TrafficTotal int64  `json:"traffic_total"`
	ExpireAt     int64  `json:"expire_at"`
	Status       uint8  `json:"status"`
}

type ResellerSubscriptionListResponse struct {
	List []ResellerPoolItem `json:"list"`
}

type RenewUserSubscribeRequest struct {
	UserSubscribeID   int64 `json:"user_subscribe_id"`
	SubscribeID       int64 `json:"subscribe_id,omitempty"`
	ChargeFromBalance bool  `json:"charge_from_balance,omitempty"`
	ResetTraffic      *bool `json:"reset_traffic,omitempty"`
	AddTraffic        int64 `json:"add_traffic,omitempty"`
	ExtendDays        int64 `json:"extend_days,omitempty"`
}

type RenewUserSubscribeResponse struct {
	UserSubscribeID int64 `json:"user_subscribe_id"`
	ExpireTime      int64 `json:"expire_time"`
	Traffic         int64 `json:"traffic"`
}

type ResetUserSubscribeTokenResponse struct {
	UserSubscribeID int64  `json:"user_subscribe_id"`
	Token           string `json:"token"`
}

type ResellerClientSubscribeItem struct {
	ID                     int64    `json:"id"`
	UserID                 int64    `json:"user_id"`
	CustomerLabel          string   `json:"customer_label,omitempty"`
	TelegramID             int64    `json:"telegram_id,omitempty"`
	SubscribeID            int64    `json:"subscribe_id"`
	PlanName               string   `json:"plan_name,omitempty"`
	CustomName             string   `json:"custom_name,omitempty"`
	Traffic                int64    `json:"traffic"`
	Download               int64    `json:"download"`
	Upload                 int64    `json:"upload"`
	Token                  string   `json:"token"`
	StartTime              int64    `json:"start_time"`
	ExpireTime             int64    `json:"expire_time"`
	Status                 uint8    `json:"status"`
	OnlineCount            int      `json:"online_count"`
	ResellerSubscriptionID int64    `json:"reseller_subscription_id,omitempty"`
	BotID                  int64    `json:"bot_id,omitempty"`
	DeviceLimit            int64    `json:"device_limit,omitempty"`
	SpeedLimit             int64    `json:"speed_limit,omitempty"`
	NodeTags               []string `json:"node_tags,omitempty"`
}

type AllUserSubscribeListResponse struct {
	Total int64                         `json:"total"`
	List  []ResellerClientSubscribeItem `json:"list"`
}

type UpdateResellerUserRequest struct {
	UserID int64 `json:"user_id"`
	Enable *bool `json:"enable,omitempty"`
}

