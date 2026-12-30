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
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

var ErrUnavailable = errors.New("payment service unavailable")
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
		http: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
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
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, ErrUnavailable
	}
	if out != nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10+1))
		if err != nil || len(data) > 512<<10 || json.Unmarshal(data, out) != nil {
			return 0, ErrUnavailable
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
	if _, err = c.send(req, &response); err != nil || response.Token == "" || response.TTL <= 0 {
		return "", ErrUnavailable
	}
	c.token = response.Token
	c.expiry = time.Now().Add(time.Duration(min(response.TTL, 3600)-30) * time.Second)
	return c.token, nil
}

func (c *Client) call(ctx context.Context, method, path string, body []byte, out any) error {
	var token string
	for range 2 {
		var err error
		token, err = c.auth(ctx, token)
		if err != nil {
			return err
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
		if status != 401 {
			return err
		}
	}
	return ErrUnavailable
}

type Link struct {
	ID           int64  `json:"idEnlace"`
	URL          string `json:"urlEnlace"`
	Reference    string `json:"identificadorEnlaceComercio"`
	Live         *bool  `json:"estaProductivo"`
	Transactions []struct {
		ID string `json:"idTransaccion"`
	} `json:"transacciones"`
}

func (c *Client) Create(ctx context.Context, ref, term string, cents int64, expires time.Time) (Link, error) {
	amount := json.Number(money.Format(cents, 2))
	body, err := json.Marshal(map[string]any{
		"identificadorEnlaceComercio": ref, "monto": amount, "nombreProducto": "Amuniva Plus " + term,
		"formaPago": map[string]bool{"permitirTarjetaCreditoDebido": true, "permitirPagoConPuntoAgricola": false, "permitirPagoEnCuotasAgricola": false, "permitirPagoEnBitcoin": false, "permitePagoQuickPay": false},
		"configuracion": map[string]any{"urlRedirect": c.origin + "/app/plus", "urlRetorno": c.origin + "/app/plus", "urlWebhook": c.origin + "/api/v1/billing/wompi/webhook",
			"esMontoEditable": false, "esCantidadEditable": false, "cantidadPorDefecto": 1, "duracionInterfazIntentoMinutos": 30, "notificarTransaccionCliente": false},
		"vigencia":     map[string]time.Time{"fechaInicio": expires.UTC().Add(-30 * time.Minute), "fechaFin": expires.UTC()},
		"limitesDeUso": map[string]int{"cantidadMaximaPagosExitosos": 1, "cantidadMaximaPagosFallidos": 5}, "datosAdicionales": map[string]string{"orden": ref},
	})
	var link Link
	if err != nil || c.call(ctx, "POST", "/EnlacePago", body, &link) != nil || !c.valid(link) {
		return Link{}, ErrUnavailable
	}
	return link, nil
}

func (c *Client) valid(link Link) bool {
	return link.ID > 0 && link.Live != nil && *link.Live == c.cfg.Live && c.ValidURL(link.URL)
}

func (c *Client) Recover(ctx context.Context, ref string) (Link, error) {
	var raw json.RawMessage
	if err := c.call(ctx, "GET", "/EnlacePago?Nombre="+url.QueryEscape(ref), nil, &raw); err != nil {
		return Link{}, err
	}
	var list []Link
	if json.Unmarshal(raw, &list) != nil {
		// Some responses wrap the list in a page. Only exact matches with
		// a validated mode and destination can be attached.
		var page map[string]json.RawMessage
		if json.Unmarshal(raw, &page) != nil {
			return Link{}, ErrUnavailable
		}
		for _, field := range page {
			var links []Link
			if json.Unmarshal(field, &links) == nil {
				list = append(list, links...)
			}
		}
	}
	var found Link
	for _, l := range list {
		if l.Reference != ref || !c.valid(l) {
			continue
		}
		if found.ID != 0 && found.ID != l.ID {
			return Link{}, ErrUnavailable
		}
		found = l
	}
	if found.ID > 0 {
		return found, nil
	}
	return Link{}, ErrUnavailable
}

func (c *Client) Inspect(ctx context.Context, id int64) (Link, error) {
	var link Link
	err := c.call(ctx, "GET", "/EnlacePago/"+strconv.FormatInt(id, 10), nil, &link)
	return link, err
}
func (c *Client) Disable(ctx context.Context, id int64) error {
	return c.call(ctx, "PUT", "/EnlacePago/"+strconv.FormatInt(id, 10)+"/desactivar", nil, nil)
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

func (c *Client) Lookup(ctx context.Context, id string) (Transaction, error) {
	var tx Transaction
	err := c.call(ctx, "GET", "/TransaccionCompra/"+url.PathEscape(id), nil, &tx)
	return tx, err
}
