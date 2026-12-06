package backend

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("backend error code %d: %s", e.Code, e.Msg)
}

func IsErrorCode(err error, code int) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code == code
	}
	return false
}

type Client struct {
	baseURL    string
	apiKey     string
	botID      int64
	httpClient *http.Client
}

func NewClient(baseURL, apiKey string, hostMappings map[string]string, insecureSkipVerify bool, botID ...int64) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL != "" && !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		baseURL = "https://" + baseURL
	}

	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err == nil && hostMappings != nil {
				if overrideIP, exists := hostMappings[host]; exists && overrideIP != "" {
					addr = net.JoinHostPort(overrideIP, port)
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: insecureSkipVerify,
		},
	}

	c := &Client{
		baseURL: baseURL,
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout:   60 * time.Second,
			Transport: transport,
		},
	}
	if len(botID) > 0 {
		c.botID = botID[0]
	}
	return c
}

func (c *Client) newRequest(ctx context.Context, method, path string, body interface{}) (*http.Request, error) {
	var bodyReader io.Reader
	if body != nil {
		jsonData, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal body: %w", err)
		}
		bodyReader = bytes.NewReader(jsonData)
	}

	url := fmt.Sprintf("%s%s", c.baseURL, path)
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	return req, nil
}

type APIResponse struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func (c *Client) do(req *http.Request, v interface{}) error {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("backend returned error status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var apiResp APIResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return fmt.Errorf("failed to decode response envelope: %w", err)
	}

	if apiResp.Code != 200 && apiResp.Code != 0 {
		return &APIError{Code: apiResp.Code, Msg: apiResp.Msg}
	}

	if v != nil && len(apiResp.Data) > 0 {
		if err := json.Unmarshal(apiResp.Data, v); err != nil {
			return fmt.Errorf("failed to decode response data: %w", err)
		}
	}

	return nil
}

func (c *Client) RegisterUser(ctx context.Context, req *UserRegisterRequest) (*UserRegisterResponse, error) {
	if req.BotID == 0 && c.botID > 0 {
		req.BotID = c.botID
	}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/user", req)
	if err != nil {
		return nil, err
	}
	var resp UserRegisterResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) UpdateUserBalance(ctx context.Context, req *BalanceUpdateRequest) error {
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/user/balance", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetUserBalanceLogs(ctx context.Context, userID int64, page, size int) (*BalanceLogsResponse, error) {
	path := fmt.Sprintf("/v1/reseller/user/balance/logs?user_id=%d&page=%d&size=%d", userID, page, size)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp BalanceLogsResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateSubscription(ctx context.Context, req *SubscribeRequest) (*SubscribeResponse, error) {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/user/subscribe", req)
	if err != nil {
		return nil, err
	}
	var resp SubscribeResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetUserSubscriptions(ctx context.Context, userID int64, page, size int, botID ...int64) (*SubscriptionListResponse, error) {
	targetBotID := c.botID
	if len(botID) > 0 && botID[0] > 0 {
		targetBotID = botID[0]
	}
	path := fmt.Sprintf("/v1/reseller/user/subscribe?user_id=%d&page=%d&size=%d", userID, page, size)
	if targetBotID > 0 {
		path = fmt.Sprintf("%s&bot_id=%d", path, targetBotID)
	}
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp SubscriptionListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetResellerSubscribeList(ctx context.Context, page, size int) (*GetResellerSubscribeListResponse, error) {
	path := fmt.Sprintf("/v1/reseller/subscribe/list?page=%d&size=%d", page, size)
	if c.botID > 0 {
		path = fmt.Sprintf("/v1/reseller/subscribe/list?page=%d&size=%d&bot_id=%d", page, size, c.botID)
	}
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp GetResellerSubscribeListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateResellerSubscribe(ctx context.Context, req *CreateResellerSubscribeRequest) error {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/subscribe", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) UpdateResellerSubscribe(ctx context.Context, req *UpdateResellerSubscribeRequest) error {
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/subscribe", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) DeleteResellerSubscribe(ctx context.Context, req *DeleteResellerSubscribeRequest) error {
	httpReq, err := c.newRequest(ctx, "DELETE", "/v1/reseller/subscribe", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetDownloadNodes(ctx context.Context, subscribeID int64) ([]DownloadNode, error) {
	path := fmt.Sprintf("/v1/reseller/user_subscribe/download_nodes?id=%d", subscribeID)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp DownloadNodesResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return resp.List, nil
}

func (c *Client) GetUserSubscribeProfile(ctx context.Context, subscribeID, nodeID int64, format string) (*Profile, error) {
	path := fmt.Sprintf("/v1/reseller/user_subscribe/profile?id=%d&node_id=%d&format=%s", subscribeID, nodeID, url.QueryEscape(format))
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp ProfileResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}

	decoded, err := base64.StdEncoding.DecodeString(resp.Content)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(resp.Content)
		if err != nil {
			return nil, fmt.Errorf("failed to base64 decode profile content: %w", err)
		}
	}

	return &Profile{
		Filename:    resp.Filename,
		ContentType: resp.ContentType,
		Content:     decoded,
	}, nil
}

func (c *Client) GetPaymentCard(ctx context.Context, botID ...int64) (*PaymentCard, error) {
	path := "/v1/reseller/payment/card"
	var targetBotID int64
	if len(botID) > 0 && botID[0] > 0 {
		targetBotID = botID[0]
	} else if c.botID > 0 {
		targetBotID = c.botID
	}
	if targetBotID > 0 {
		path = fmt.Sprintf("/v1/reseller/payment/card?bot_id=%d", targetBotID)
	}

	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp PaymentCard
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) UpsertPaymentCard(ctx context.Context, card *PaymentCard) error {
	if card.BotID == 0 && c.botID > 0 {
		card.BotID = c.botID
	}
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/payment/card", card)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetPaymentMethods(ctx context.Context) ([]PaymentMethodItem, error) {
	httpReq, err := c.newRequest(ctx, "GET", "/v1/reseller/payment/method/list?page=1&size=100&enable=true", nil)
	if err != nil {
		return nil, err
	}
	var resp PaymentMethodListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return resp.List, nil
}

func (c *Client) CreateCustomerCheckout(ctx context.Context, req *CustomerCheckoutRequest) (*CustomerCheckoutResponse, error) {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/payment/checkout", req)
	if err != nil {
		return nil, err
	}
	var resp CustomerCheckoutResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateRecharge(ctx context.Context, req *CreateRechargeRequest) (*RechargeOrder, error) {
	if req.BotID == 0 && c.botID > 0 {
		req.BotID = c.botID
	}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/recharge", req)
	if err != nil {
		return nil, err
	}
	var resp RechargeOrder
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetRechargeList(ctx context.Context, tier, status string, page, size int) (*RechargeListResponse, error) {
	path := fmt.Sprintf("/v1/reseller/recharge/list?tier=%s&status=%s&page=%d&size=%d",
		url.QueryEscape(tier), url.QueryEscape(status), page, size)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp RechargeListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetRechargeReceipt(ctx context.Context, id int64) (*RechargeReceiptResponse, error) {
	path := fmt.Sprintf("/v1/reseller/recharge/receipt?id=%d", id)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp RechargeReceiptResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) ReviewRecharge(ctx context.Context, req *RechargeReviewRequest) error {
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/recharge/review", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetExchangeRate(ctx context.Context) (*GetResellerExchangeRateResponse, error) {
	httpReq, err := c.newRequest(ctx, "GET", "/v1/reseller/exchange_rate", nil)
	if err != nil {
		return nil, err
	}
	var resp GetResellerExchangeRateResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetBaseURL() string {
	return c.baseURL
}

func (c *Client) GetSiteConfig(ctx context.Context) (*SiteConfigData, error) {
	httpReq, err := c.newRequest(ctx, "GET", "/v1/common/site/config", nil)
	if err != nil {
		return nil, err
	}
	var data SiteConfigData
	if err := c.do(httpReq, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) VerifyPairCode(ctx context.Context, code string, chatID int64) (*VerifyPairCodeResponse, error) {
	reqData := map[string]interface{}{
		"code":    code,
		"chat_id": chatID,
	}
	if c.botID > 0 {
		reqData["bot_id"] = c.botID
	}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/hosting/bot/verify_pair_code", reqData)
	if err != nil {
		return nil, err
	}
	var resp VerifyPairCodeResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type VerifyPairCodeResponse struct {
	Status bool   `json:"status"`
	Msg    string `json:"msg"`
}

type GetBotAdminIDsResponse struct {
	AdminChatIDs string `json:"admin_chat_ids"`
}

func (c *Client) GetBotAdminIDs(ctx context.Context) (*GetBotAdminIDsResponse, error) {
	path := "/v1/reseller/hosting/bot/admin_ids"
	if c.botID > 0 {
		path = fmt.Sprintf("%s?bot_id=%d", path, c.botID)
	}
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp GetBotAdminIDsResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type GetResellerSubscribeDomainResponse struct {
	SubscribeDomain string `json:"subscribe_domain"`
	GenericDomain   string `json:"generic_domain,omitempty"`
	EffectiveDomain string `json:"effective_domain"`
}

func (c *Client) GetResellerSubscribeDomain(ctx context.Context) (*GetResellerSubscribeDomainResponse, error) {
	httpReq, err := c.newRequest(ctx, "GET", "/v1/reseller/subscribe_domain", nil)
	if err != nil {
		return nil, err
	}
	var resp GetResellerSubscribeDomainResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type UpdateResellerSubscribeDomainRequest struct {
	SubscribeDomain string `json:"subscribe_domain,omitempty"`
}

func (c *Client) UpdateResellerSubscribeDomain(ctx context.Context, domain string) error {
	req := UpdateResellerSubscribeDomainRequest{
		SubscribeDomain: domain,
	}
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/subscribe_domain", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetBotConfig(ctx context.Context, botID ...int64) (*BotConfig, error) {
	path := "/v1/reseller/hosting/bot/config"
	targetBotID := c.botID
	if len(botID) > 0 && botID[0] > 0 {
		targetBotID = botID[0]
	}
	if targetBotID > 0 {
		path = fmt.Sprintf("/v1/reseller/hosting/bots/%d/config", targetBotID)
	}

	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp BotConfig
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) UpdateBotConfig(ctx context.Context, cfg *BotConfigUpdate) (*BotConfig, error) {
	path := "/v1/reseller/hosting/bot/config"
	if cfg != nil && cfg.BotID != nil && *cfg.BotID > 0 {
		path = fmt.Sprintf("/v1/reseller/hosting/bots/%d/config", *cfg.BotID)
	} else if c.botID > 0 {
		path = fmt.Sprintf("/v1/reseller/hosting/bots/%d/config", c.botID)
	}

	httpReq, err := c.newRequest(ctx, "PUT", path, cfg)
	if err != nil {
		return nil, err
	}
	var resp BotConfig
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetBotUsers(ctx context.Context, botID ...int64) ([]BotUserItem, error) {
	path := "/v1/reseller/hosting/bot/users"
	targetBotID := c.botID
	if len(botID) > 0 && botID[0] > 0 {
		targetBotID = botID[0]
	}
	if targetBotID > 0 {
		path = fmt.Sprintf("/v1/reseller/hosting/bots/%d/users", targetBotID)
	}

	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp GetBotUsersResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return resp.List, nil
}

func (c *Client) GetResellerDashboard(ctx context.Context) (*ResellerDashboardResponse, error) {
	httpReq, err := c.newRequest(ctx, "GET", "/v1/reseller/dashboard", nil)
	if err != nil {
		return nil, err
	}
	var resp ResellerDashboardResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetResellerSubscriptions(ctx context.Context) ([]ResellerPoolItem, error) {
	httpReq, err := c.newRequest(ctx, "GET", "/v1/reseller/subscription/list", nil)
	if err != nil {
		return nil, err
	}
	var resp ResellerSubscriptionListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return resp.List, nil
}

func (c *Client) RenewUserSubscribe(ctx context.Context, req *RenewUserSubscribeRequest) (*RenewUserSubscribeResponse, error) {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/user/subscribe/renew", req)
	if err != nil {
		return nil, err
	}
	var resp RenewUserSubscribeResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) ResetUserSubscribeToken(ctx context.Context, subID int64) (*ResetUserSubscribeTokenResponse, error) {
	req := map[string]int64{"user_subscribe_id": subID}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/user/subscribe/reset_token", req)
	if err != nil {
		return nil, err
	}
	var resp ResetUserSubscribeTokenResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetAllUserSubscriptions(ctx context.Context, page, size int, search string, expiringWithinHours int64) (*AllUserSubscribeListResponse, error) {
	path := fmt.Sprintf("/v1/reseller/user/subscribe/list?page=%d&size=%d", page, size)
	if c.botID > 0 {
		path = fmt.Sprintf("%s&bot_id=%d", path, c.botID)
	}
	if strings.TrimSpace(search) != "" {
		path = fmt.Sprintf("%s&search=%s", path, url.QueryEscape(strings.TrimSpace(search)))
	}
	if expiringWithinHours > 0 {
		path = fmt.Sprintf("%s&expiring_within_hours=%d", path, expiringWithinHours)
	}
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp AllUserSubscribeListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) UpdateResellerUser(ctx context.Context, req *UpdateResellerUserRequest) error {
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/user", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) UpdateUserSubscribe(ctx context.Context, req *UpdateUserSubscribeRequest) error {
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/user/subscribe", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) ClaimTrial(ctx context.Context, req *ClaimTrialRequest) (*ClaimTrialResponse, error) {
	if req.BotID == 0 && c.botID > 0 {
		req.BotID = c.botID
	}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/user/trial", req)
	if err != nil {
		return nil, err
	}
	var resp ClaimTrialResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetSubConnections(ctx context.Context, subID int64) (*SubConnectionsResponse, error) {
	path := fmt.Sprintf("/v1/reseller/user/subscribe/connections?id=%d", subID)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp SubConnectionsResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateResellerTicket(ctx context.Context, req *CreateResellerTicketRequest) (*CreateResellerTicketResponse, error) {
	if req.BotID == 0 && c.botID > 0 {
		req.BotID = c.botID
	}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/ticket", req)
	if err != nil {
		return nil, err
	}
	var resp CreateResellerTicketResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateResellerTicketFollow(ctx context.Context, req *CreateResellerTicketFollowRequest) error {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/ticket/follow", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetResellerCoupons(ctx context.Context, page, size int, search string) (*GetResellerCouponListResponse, error) {
	path := fmt.Sprintf("/v1/reseller/coupon/list?page=%d&size=%d&search=%s", page, size, url.QueryEscape(search))
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp GetResellerCouponListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateResellerCoupon(ctx context.Context, req *CreateResellerCouponRequest) error {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/coupon", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) UpdateResellerCoupon(ctx context.Context, req *UpdateResellerCouponRequest) error {
	httpReq, err := c.newRequest(ctx, "PUT", "/v1/reseller/coupon", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) DeleteResellerCoupon(ctx context.Context, id int64) error {
	httpReq, err := c.newRequest(ctx, "DELETE", "/v1/reseller/coupon", map[string]int64{"id": id})
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) ValidateCoupon(ctx context.Context, req *ValidateCouponRequest) (*ValidateCouponResponse, error) {
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/coupon/validate", req)
	if err != nil {
		return nil, err
	}
	var resp ValidateCouponResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) CreateAnnouncement(ctx context.Context, req *CreateAnnouncementRequest) error {
	if req.BotID == 0 && c.botID > 0 {
		req.BotID = c.botID
	}
	httpReq, err := c.newRequest(ctx, "POST", "/v1/reseller/announcement", req)
	if err != nil {
		return err
	}
	return c.do(httpReq, nil)
}

func (c *Client) GetSubscribeClients(ctx context.Context, tags []string) (*GetSubscribeClientResponse, error) {
	path := "/v1/common/client"
	if len(tags) > 0 {
		path += "?tags=" + url.QueryEscape(strings.Join(tags, ","))
	}
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp GetSubscribeClientResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetSubTrafficLogs(ctx context.Context, subID int64, days int) (*SubTrafficLogsResponse, error) {
	path := fmt.Sprintf("/v1/reseller/user/subscribe/traffic_logs?id=%d&days=%d", subID, days)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp SubTrafficLogsResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetUserOrders(ctx context.Context, userID int64, page, size int) (*RechargeListResponse, error) {
	path := fmt.Sprintf("/v1/reseller/user/orders?user_id=%d&page=%d&size=%d", userID, page, size)
	httpReq, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp RechargeListResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}


