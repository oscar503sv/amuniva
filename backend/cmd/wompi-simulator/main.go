// Disposable redirect-only checkout for the local Playwright stack.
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
	Reference string      `json:"identificadorEnlaceComercio"`
	Amount    json.Number `json:"monto"`
	Config    struct {
		Redirect string `json:"urlRedirect"`
	} `json:"configuracion"`
	Additional struct {
		Order string `json:"orden"`
	} `json:"datosAdicionales"`
	Method struct {
		Card bool `json:"permitirTarjetaCreditoDebido"`
	} `json:"formaPago"`
}

func main() {
	secret, err := os.ReadFile("/run/secrets/wompi_secret")
	if err != nil || len(secret) == 0 {
		os.Exit(1)
	}
	var links, transactions sync.Map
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
			!in.Method.Card || in.Reference == "" || in.Reference != in.Additional.Order || !strings.HasPrefix(in.Config.Redirect, "http://localhost:") ||
			(in.Amount != "6.99" && in.Amount != "59.99") {
			w.WriteHeader(400)
			return
		}
		id := time.Now().UnixNano()
		links.Store(fmt.Sprint(id), in)
		_ = json.NewEncoder(w).Encode(map[string]any{"idEnlace": id, "urlEnlace": fmt.Sprintf("http://localhost:24729/pay/%d", id), "estaProductivo": false})
	})
	mux.HandleFunc("GET /pay/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		stored, ok := links.LoadAndDelete(id)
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
