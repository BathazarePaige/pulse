// Package payfake is a payment provider for a laptop. It's a prop: it stands in
// for the company that holds the money, so it has its own state, in memory, and
// no access to anything of ours. It speaks plain HTTP and JSON, takes tokens
// instead of cards, honours idempotency keys, and tells us how each charge went
// later, in a webhook signed with a secret we share.
package payfake

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tokens is what the provider's own payment page hands out, one per test card:
// what happens when it's charged. Nothing else is accepted.
var Tokens = map[string]string{
	"tok_visa":     "",              // always pays
	"tok_declined": "card_declined", // never does
}

// Server is the provider.
type Server struct {
	key, secret, hook string
	decide            time.Duration // how long a charge takes to succeed or fail
	refuse            []string      // the domains its fraud rules won't open a customer for
	log               *slog.Logger
	client            *http.Client

	keys      sync.Mutex // held through a request with an idempotency key
	mu        sync.Mutex
	customers map[string]bool   // by ID
	methods   map[string]string // ID: the token it came from
	charges   []*Charge         // in the order they were made
	answers   map[string]answer // by idempotency key: the first answer
	events    []*Delivery       // in the order they happened
}

// A Charge is a request for money, and how it went.
type Charge struct {
	ID       string            `json:"id"`
	Customer string            `json:"customer"`
	Method   string            `json:"method"`
	Amount   int64             `json:"amount"`
	Currency string            `json:"currency"`
	Status   string            `json:"status"`
	Failure  string            `json:"failure,omitempty"`
	Metadata map[string]string `json:"metadata"`
}

// An Event is what we send to the webhook.
type Event struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Charge Charge `json:"charge"`
}

// A Delivery is an event as it last went out: the body, and its signature.
type Delivery struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	Signature string `json:"signature"`
}

// answer is a response to a request with an idempotency key, kept for a repeat.
type answer struct {
	request []byte
	status  int
	body    []byte
}

// New returns a provider that accepts the API key key, and sends its events to
// the webhook URL hook, signed with secret.
func New(key, secret, hook string, log *slog.Logger) *Server {
	return &Server{
		key: key, secret: secret, hook: hook, decide: time.Second, log: log,
		client:    &http.Client{Timeout: 5 * time.Second},
		customers: map[string]bool{}, methods: map[string]string{},
		answers: map[string]answer{},
	}
}

// Handler is the provider's API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/customers", s.newCustomer)
	mux.HandleFunc("POST /v1/customers/{id}/methods", s.newMethod)
	mux.HandleFunc("POST /v1/charges", s.newCharge)
	mux.HandleFunc("GET /v1/charges", s.listCharges)
	mux.HandleFunc("GET /v1/events", s.listEvents)
	mux.HandleFunc("POST /v1/events/{id}/resend", s.resend)
	return s.authorized(s.idempotent(mux))
}

// authorized lets in only requests with our secret API key.
func (s *Server) authorized(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+s.key {
			reply(w, http.StatusUnauthorized, problem("a valid API key, please"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// idempotent answers a POST with an Idempotency-Key it has seen before with the
// first answer, word for word, and does nothing again.
func (s *Server) idempotent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		if r.Method != http.MethodPost || key == "" {
			next.ServeHTTP(w, r)
			return
		}
		// One request with a key at a time: two at once with the same key
		// must not both get past the check below.
		s.keys.Lock()
		defer s.keys.Unlock()
		var body bytes.Buffer
		if _, err := body.ReadFrom(http.MaxBytesReader(w, r.Body, 1<<20)); err != nil {
			reply(w, http.StatusBadRequest, problem("can't read the request"))
			return
		}
		s.mu.Lock()
		first, seen := s.answers[key]
		s.mu.Unlock()
		if seen {
			if !bytes.Equal(first.request, body.Bytes()) {
				reply(w, http.StatusUnprocessableEntity, problem("that key was used for another request"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Idempotent-Replayed", "true")
			w.WriteHeader(first.status)
			_, _ = w.Write(first.body)
			return
		}
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		r.Body = io.NopCloser(bytes.NewReader(body.Bytes()))
		next.ServeHTTP(rec, r)
		s.mu.Lock()
		s.answers[key] = answer{request: body.Bytes(), status: rec.status, body: rec.body.Bytes()}
		s.mu.Unlock()
	})
}

// Refuse sets the domains whose addresses get no customer, the way a real
// provider's fraud rules turn some away. It's final: asking again gets the same no.
func (s *Server) Refuse(domains ...string) {
	s.refuse = domains
}

func (s *Server) newCustomer(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, problem("a customer is JSON"))
		return
	}
	_, domain, _ := strings.Cut(in.Email, "@")
	if slices.Contains(s.refuse, strings.ToLower(domain)) {
		reply(w, http.StatusPaymentRequired, problem("a throwaway address"))
		return
	}
	id := newID("cus")
	s.mu.Lock()
	s.customers[id] = true
	s.mu.Unlock()
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) newMethod(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, problem("a token, please"))
		return
	}
	if _, ok := Tokens[in.Token]; !ok {
		reply(w, http.StatusBadRequest, problem("no such token"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.customers[r.PathValue("id")] {
		reply(w, http.StatusNotFound, problem("no such customer"))
		return
	}
	id := newID("pm")
	s.methods[id] = in.Token
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) newCharge(w http.ResponseWriter, r *http.Request) {
	var c Charge
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil || c.Amount <= 0 {
		reply(w, http.StatusBadRequest, problem("a customer, a method and an amount, please"))
		return
	}
	s.mu.Lock()
	token, ok := s.methods[c.Method]
	if !ok || !s.customers[c.Customer] {
		s.mu.Unlock()
		reply(w, http.StatusBadRequest, problem("no such customer or method"))
		return
	}
	c.ID, c.Status = newID("ch"), "pending"
	s.charges = append(s.charges, &c)
	s.mu.Unlock()
	s.log.Info("charge accepted", "charge", c.ID, "amount", c.Amount, "currency", c.Currency)
	// Like a real provider, it answers at once and decides a moment later.
	time.AfterFunc(s.decide, func() { s.settle(&c, Tokens[token]) })
	reply(w, http.StatusCreated, c)
}

// settle decides a charge, and tells the webhook.
func (s *Server) settle(c *Charge, failure string) {
	s.mu.Lock()
	c.Status, c.Failure = "succeeded", failure
	if failure != "" {
		c.Status = "failed"
	}
	id := newID("evt")
	body, _ := json.Marshal(Event{ID: id, Type: "charge." + c.Status, Charge: *c})
	d := &Delivery{ID: id, Body: string(body)}
	s.events = append(s.events, d)
	s.mu.Unlock()
	go s.deliver(d)
}

// deliver sends an event to the webhook until it answers 2xx, waiting twice as
// long after each failed try, and gives up after about an hour.
func (s *Server) deliver(d *Delivery) {
	wait := time.Second
	for try := 1; ; try++ {
		status, err := s.send(d)
		if err == nil && status < 300 {
			s.log.Info("webhook delivered", "event", d.ID, "try", try)
			return
		}
		if wait > time.Hour {
			s.log.Error("webhook given up", "event", d.ID)
			return
		}
		s.log.Warn("webhook failed, will try again",
			"event", d.ID, "status", status, "err", err, "in", wait.String())
		time.Sleep(wait)
		wait *= 2
	}
}

// send signs the event with the time it goes out, and posts it.
func (s *Server) send(d *Delivery) (int, error) {
	t := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(t + "." + d.Body))
	signature := "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
	s.mu.Lock()
	d.Signature = signature
	s.mu.Unlock()
	req, err := http.NewRequest(http.MethodPost, s.hook, strings.NewReader(d.Body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Payfake-Signature", signature)
	res, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}

func (s *Server) listCharges(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply(w, http.StatusOK, map[string]any{"charges": s.charges})
}

// listEvents is every event, as it last went out: a provider's dashboard shows
// the same, and a prop's lets us play the attacker with real deliveries.
func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply(w, http.StatusOK, map[string]any{"events": s.events})
}

// resend delivers an event again, as a provider does when it isn't sure we got it.
func (s *Server) resend(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	i := slices.IndexFunc(s.events, func(d *Delivery) bool { return d.ID == r.PathValue("id") })
	var d *Delivery
	if i >= 0 {
		d = s.events[i]
	}
	s.mu.Unlock()
	if d == nil {
		reply(w, http.StatusNotFound, problem("no such event"))
		return
	}
	status, err := s.send(d)
	if err != nil {
		reply(w, http.StatusBadGateway, problem(err.Error()))
		return
	}
	reply(w, http.StatusOK, map[string]any{"event": d.ID, "webhook_answered": status})
}

func newID(prefix string) string {
	return prefix + "_" + rand.Text()[:16]
}

func problem(msg string) map[string]string {
	return map[string]string{"error": msg}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// recorder keeps a copy of a response, for the next request with its key.
type recorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}
