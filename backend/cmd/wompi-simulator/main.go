// Disposable hosted checkout for the local Playwright stack.
package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type checkout struct {
	Name      string          `json:"nombreProducto"`
	Vigencia  json.RawMessage `json:"vigencia"`
	Limits    json.RawMessage `json:"limitesDeUso"`
	Reference string          `json:"identificadorEnlaceComercio"`
	Amount    json.Number     `json:"monto"`
	Config    struct {
		Receipt  bool   `json:"notificarTransaccionCliente"`
		Redirect string `json:"urlRedirect"`
	} `json:"configuracion"`
	Additional struct {
		Order string `json:"orden"`
	} `json:"datosAdicionales"`
	Method struct {
		Nequi *bool `json:"permitePagoNequi"`
		Card  bool  `json:"permitirTarjetaCreditoDebido"`
	} `json:"formaPago"`
}

func main() {
	secret, err := os.ReadFile("/run/secrets/wompi_secret")
	if err != nil || len(secret) == 0 {
		os.Exit(1)
	}
	var links, transactions, disabled sync.Map
	detail := func(id string, in checkout) map[string]any {
		_, off := disabled.Load(id)
		url := "http://localhost:24798/pay/" + id
		return map[string]any{"idEnlace": json.Number(id), "nombreEnlace": in.Reference, "urlEnlace": url, "urlEnlaceLargo": url, "estaProductivo": false, "usable": !off, "transacciones": []string{}, "transaccionCompra": nil, "cantidadPagosExitosos": 0, "vigencia": in.Vigencia, "limitesDeUso": in.Limits}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connect/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_secret") != string(secret) || r.FormValue("audience") != "wompi_api" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"local","expires_in":3600}`))
	})
	mux.HandleFunc("POST /EnlacePago", func(w http.ResponseWriter, r *http.Request) {
		var in checkout
		if r.Header.Get("Authorization") != "Bearer local" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil ||
			!in.Config.Receipt || in.Method.Nequi == nil || *in.Method.Nequi || !in.Method.Card || in.Reference == "" || in.Reference != in.Additional.Order || !strings.HasPrefix(in.Config.Redirect, "http://localhost:") ||
			(in.Amount != "6.99" && in.Amount != "59.99") {
			w.WriteHeader(400)
			return
		}
		id := time.Now().UnixNano()
		links.Store(fmt.Sprint(id), in)
		_ = json.NewEncoder(w).Encode(map[string]any{"idEnlace": id, "urlEnlace": fmt.Sprintf("http://localhost:24798/pay/%d", id), "estaProductivo": false})
	})
	mux.HandleFunc("GET /EnlacePago", func(w http.ResponseWriter, r *http.Request) {
		results := []map[string]any{}
		links.Range(func(key, value any) bool {
			in := value.(checkout)
			if in.Reference == r.URL.Query().Get("Nombre") {
				results = append(results, detail(key.(string), in))
			}
			return true
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"paginaActual": 1, "totalPaginas": 1, "cantidadPorPagina": 10, "totalDeElementos": len(results), "resultado": results})
	})
	mux.HandleFunc("GET /EnlacePago/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		stored, ok := links.Load(id)
		if !ok {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(detail(id, stored.(checkout)))
	})
	mux.HandleFunc("PUT /EnlacePago/{id}/desactivar", func(w http.ResponseWriter, r *http.Request) {
		disabled.Store(r.PathValue("id"), true)
		w.WriteHeader(200)
	})
	mux.HandleFunc("GET /pay/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		_, off := disabled.Load(id)
		stored, ok := links.Load(id)
		if off {
			w.WriteHeader(410)
			return
		}
		if !ok {
			w.WriteHeader(404)
			return
		}
		in := stored.(checkout)
		data := make([]byte, 16)
		_, _ = rand.Read(data)
		tx := fmt.Sprintf("%x-%x-%x-%x-%x", data[:4], data[4:6], data[6:8], data[8:10], data[10:])
		transactions.Store(tx, in)
		mac := hmac.New(sha256.New, secret)
		if r.URL.Query().Get("webhook") == "1" {
			raw, _ := json.Marshal(map[string]string{"IdTransaccion": tx})
			_, _ = mac.Write(raw)
			_ = json.NewEncoder(w).Encode(map[string]string{"raw": string(raw), "signature": hex.EncodeToString(mac.Sum(nil))})
			return
		}
		_, _ = mac.Write([]byte(in.Reference + tx + id + in.Amount.String()))
		q := url.Values{"idTransaccion": {tx}, "idEnlace": {id}, "monto": {in.Amount.String()}, "identificadorEnlaceComercio": {in.Reference}, "hash": {hex.EncodeToString(mac.Sum(nil))}}
		http.Redirect(w, r, in.Config.Redirect+"?"+q.Encode(), http.StatusSeeOther)
	})
	mux.HandleFunc("GET /TransaccionCompra/{id}", func(w http.ResponseWriter, r *http.Request) {
		stored, ok := transactions.Load(r.PathValue("id"))
		if !ok {
			w.WriteHeader(404)
			return
		}
		in := stored.(checkout)
		_ = json.NewEncoder(w).Encode(map[string]any{"monto": in.Amount, "formaPago": "PagoNormal", "esReal": false, "resultadoTransaccion": "ExitosaAprobada", "esAprobada": true, "datosAdicionales": in.Additional})
	})
	srv := http.Server{Addr: ":8091", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if srv.ListenAndServe() != nil {
		os.Exit(1)
	}
}
