// Package wompi is the only adapter for hosted Plus payment links.
// Never propagate upstream bodies, credentials, URLs or transport errors.
package wompi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/billing"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

var ErrUnavailable = errors.New("payment service unavailable")

func failure(class string) error {
	slog.Warn("payment gateway failure", "class", class)
	return ErrUnavailable
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]{0,16})(\.[0-9]{1,2}0*)?$`)

func Minor(s string) (int64, error) {
	if !decimal.MatchString(s) {
		return 0, errors.New("invalid payment amount")
	}
	dollars, fraction, _ := strings.Cut(s, ".")
	return strconv.ParseInt(dollars+(fraction + "00")[:2], 10, 64)
}

type Client struct {
	cfg                   config.Billing
	http                  *http.Client
	api, identity, origin string
	mu                    sync.Mutex
	token                 string
	expiry                time.Time
}

func New(cfg config.Billing, origin string) *Client {
	c := &Client{cfg: cfg, origin: origin, api: "https://api.wompi.sv", identity: "https://id.wompi.sv/connect/token",
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if cfg.Simulator {
		c.api = "http://wompi:8091"
		c.identity = c.api + "/connect/token"
	}
	return c
}

func (c *Client) ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Path == "" || len(raw) > 2048 || strings.ContainsAny(raw, "\\ \t\n\r") {
		return false
	}
	if c.cfg.Simulator {
		return u.Scheme == "http" && u.Host == "localhost:24729"
	}
	return u.Scheme == "https" && (u.Host == "s.wompi.sv" || u.Host == "pagos.wompi.sv")
}

func (c *Client) Signed(data []byte, signature string) bool {
	sig, err := hex.DecodeString(signature)
	mac := hmac.New(sha256.New, []byte(c.cfg.Secret))
	_, _ = mac.Write(data)
	return err == nil && hmac.Equal(mac.Sum(nil), sig)
}

func (c *Client) send(req *http.Request, out any) (int, error) {
	limit := 5 * time.Second
	create := req.Method == "POST" && req.URL.Path == "/EnlacePago"
	if create {
		limit = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(req.Context(), limit)
	defer cancel()
	var connected atomic.Bool
	if create {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	}
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		class := "connection"
		if errors.Is(err, context.DeadlineExceeded) {
			class = "timeout"
		}
		cause := failure(class)
		if create && !connected.Load() {
			cause = errors.Join(cause, billing.ErrNotSent)
		}
		return 0, cause
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		class := "invalid_response"
		switch {
		case resp.StatusCode == 401 || resp.StatusCode == 403:
			class = "credentials"
		case resp.StatusCode >= 500:
			class = "5xx"
		case resp.StatusCode >= 400:
			class = "4xx"
		}
		cause := failure(class)
		// An explicit rejection is safe to retry on the same reservation.
		// A request timeout gives no evidence of whether a link was created.
		if create && resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout {
			cause = errors.Join(cause, billing.ErrNotSent)
		}
		return resp.StatusCode, cause
	}
	if out != nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10+1))
		if err != nil || len(data) > 512<<10 || json.Unmarshal(data, out) != nil {
			return 0, failure("invalid_response")
		}
	}
	return resp.StatusCode, nil
}

func (c *Client) auth(ctx context.Context, invalid string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != invalid && time.Now().Before(c.expiry) {
		return c.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.cfg.ClientID}, "client_secret": {c.cfg.Secret}, "audience": {"wompi_api"}}
	req, err := http.NewRequestWithContext(ctx, "POST", c.identity, strings.NewReader(form.Encode()))
	if err != nil {
		return "", ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var response struct {
		Token string `json:"access_token"`
		TTL   int    `json:"expires_in"`
	}
	if _, err = c.send(req, &response); err != nil {
		return "", err
	}
	if response.Token == "" || response.TTL <= 0 {
		return "", failure("invalid_response")
	}
	c.token = response.Token
	c.expiry = time.Now().Add(time.Duration(min(response.TTL, 3600)-30) * time.Second)
	return c.token, nil
}

func (c *Client) call(ctx context.Context, method, path string, body []byte, out any) error {
	var token string
	for attempt := range 2 {
		var err error
		token, err = c.auth(ctx, token)
		if err != nil {
			return errors.Join(err, billing.ErrNotSent)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.api+path, bytes.NewReader(body))
		if err != nil {
			return ErrUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		status, err := c.send(req, out)
		if status != http.StatusUnauthorized || attempt == 1 {
			return err
		}
	}
	return ErrUnavailable
}

type PaymentRef struct {
	ID string `json:"idTransaccion"`
}

type Link struct {
	ID           int64        `json:"idEnlace"`
	URL          string       `json:"urlEnlace"`
	Reference    string       `json:"nombreEnlace"`
	Live         *bool        `json:"estaProductivo"`
	Transactions []PaymentRef `json:"transacciones"`
	Purchase     *PaymentRef  `json:"transaccionCompra"`
}

func (c *Client) Create(ctx context.Context, ref, term string, cents int64, expires time.Time) (billing.Link, error) {
	name := "Amuniva Plus - 1 mes"
	if term == "YEAR" {
		name = "Amuniva Plus - 12 meses"
	}
	amount := json.Number(money.Format(cents, 2))
	body, err := json.Marshal(map[string]any{
		"identificadorEnlaceComercio": ref, "monto": amount, "nombreProducto": name,
		"formaPago": map[string]bool{"permitirTarjetaCreditoDebido": true, "permitirPagoConPuntoAgricola": false, "permitirPagoEnCuotasAgricola": false, "permitirPagoEnBitcoin": false, "permitePagoQuickPay": false, "permitePagoNequi": false},
		"configuracion": map[string]any{"urlRedirect": c.origin + "/app/plus", "urlRetorno": c.origin + "/app/plus", "urlWebhook": c.origin + "/api/v1/billing/wompi/webhook",
			"esMontoEditable": false, "esCantidadEditable": false, "cantidadPorDefecto": 1, "duracionInterfazIntentoMinutos": 30, "notificarTransaccionCliente": true},
		"vigencia":     map[string]time.Time{"fechaInicio": expires.UTC().Add(-30 * time.Minute), "fechaFin": expires.UTC()},
		"limitesDeUso": map[string]int{"cantidadMaximaPagosExitosos": 1, "cantidadMaximaPagosFallidos": 5}, "datosAdicionales": map[string]string{"orden": ref},
	})
	var link Link
	if err != nil {
		return billing.Link{}, errors.Join(ErrUnavailable, billing.ErrNotSent)
	}
	if err = c.call(ctx, "POST", "/EnlacePago", body, &link); err != nil {
		return billing.Link{}, err
	}
	if !c.valid(link) {
		return billing.Link{}, failure("invalid_response")
	}
	return hosted(link), nil
}

func (c *Client) valid(link Link) bool {
	return link.ID > 0 && link.Live != nil && *link.Live == c.cfg.Live && c.ValidURL(link.URL)
}

func (c *Client) Recover(ctx context.Context, ref string) (billing.Link, error) {
	var page struct {
		Resultado    []Link
		TotalPaginas int
	}
	if err := c.call(ctx, "GET", "/EnlacePago?Nombre="+url.QueryEscape(ref), nil, &page); err != nil {
		return billing.Link{}, err
	}
	if page.TotalPaginas > 1 {
		return billing.Link{}, failure("ambiguous_reference")
	}
	var found Link
	for _, l := range page.Resultado {
		if l.Reference != ref || !c.valid(l) {
			continue
		}
		if found.ID != 0 && found.ID != l.ID {
			return billing.Link{}, failure("invalid_response")
		}
		found = l
	}
	if found.ID > 0 {
		return hosted(found), nil
	}
	return billing.Link{}, failure("invalid_response")
}

func (c *Client) Inspect(ctx context.Context, id string, ref string) (billing.Link, error) {
	if !validLinkID(id) {
		return billing.Link{}, failure("invalid_response")
	}
	var link Link
	err := c.call(ctx, "GET", "/EnlacePago/"+id, nil, &link)
	if err != nil {
		return billing.Link{}, err
	}
	if !c.valid(link) || strconv.FormatInt(link.ID, 10) != id || link.Reference != ref {
		return billing.Link{}, failure("invalid_response")
	}
	if link.Purchase != nil {
		link.Transactions = append(link.Transactions, *link.Purchase)
	}
	return hosted(link), nil
}
func (c *Client) Disable(ctx context.Context, id string) error {
	if !validLinkID(id) {
		return failure("invalid_response")
	}
	return c.call(ctx, "PUT", "/EnlacePago/"+id+"/desactivar", nil, nil)
}

type Transaction struct {
	ID                   string `json:"idTransaccion"`
	ResultadoTransaccion string
	EsAprobada           *bool
	EsReal               *bool
	Monto                json.RawMessage
	FormaPago            string
	DatosAdicionales     struct{ Orden string }
}

func hosted(link Link) billing.Link {
	out := billing.Link{ID: strconv.FormatInt(link.ID, 10), URL: link.URL}
	for _, tx := range link.Transactions {
		if billing.ValidID(tx.ID) {
			out.Transactions = append(out.Transactions, strings.ToLower(tx.ID))
		}
	}
	return out
}

func validLinkID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0 && id == strconv.FormatInt(n, 10)
}

func (c *Client) ValidReturn(r billing.Return) bool {
	return validLinkID(r.Link) && billing.ValidID(r.Transaction) && c.Signed([]byte(r.Order+r.Transaction+r.Link+r.Amount), r.Hash)
}

func (c *Client) Webhook(raw []byte, signature string) (string, bool) {
	var body struct {
		ID string `json:"IdTransaccion"`
	}
	if !c.Signed(raw, signature) || json.Unmarshal(raw, &body) != nil || !billing.ValidID(body.ID) {
		return "", false
	}
	return strings.ToLower(body.ID), true
}

func (c *Client) Lookup(ctx context.Context, id string) (billing.Payment, error) {
	var tx Transaction
	if !billing.ValidID(id) {
		return billing.Payment{}, failure("invalid_response")
	}
	if err := c.call(ctx, "GET", "/TransaccionCompra/"+url.PathEscape(id), nil, &tx); err != nil {
		return billing.Payment{}, err
	}
	if tx.EsAprobada == nil || tx.EsReal == nil || (tx.ID != "" && !strings.EqualFold(tx.ID, id)) {
		return billing.Payment{}, failure("invalid_response")
	}
	if !*tx.EsAprobada || tx.ResultadoTransaccion != "ExitosaAprobada" {
		return billing.Payment{}, nil
	}
	cents, err := Minor(string(tx.Monto))
	if err != nil {
		return billing.Payment{}, failure("invalid_response")
	}
	return billing.Payment{ID: strings.ToLower(id), Order: tx.DatosAdicionales.Orden, Amount: cents, Currency: "USD", Approved: true, Live: *tx.EsReal, Supported: tx.FormaPago == "PagoNormal"}, nil
}
