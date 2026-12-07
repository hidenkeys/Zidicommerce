package assistant

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/organization"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (*Service, auth.CurrentUser) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&organization.Organization{}, &organization.User{}, &organization.OrganizationMembership{}, &organization.OrganizationInvitation{}, &organization.AuditLog{}, &core.Store{}, &core.StoreHour{}, &core.StoreFulfilmentMode{}, &core.StoreUserAssignment{}, &core.Category{}, &core.Product{}, &core.Variant{}, &core.ProductImage{}, &core.InventoryLevel{}, &core.MerchantImportJob{}, &Session{}, &Message{}, &Proposal{}, &Usage{}); err != nil {
		t.Fatal(err)
	}
	a := auth.CurrentUser{ID: uuid.New(), OrganizationID: uuid.New(), Role: authz.MerchantAdmin}
	if err := db.Create(&organization.Organization{ID: a.OrganizationID, Name: "Test", Slug: uuid.NewString(), Currency: "NGN"}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(db, core.NewService(db, nil), nil, nil, Options{Mock: true, Model: "mock-chat", ImportModel: "mock-import", MonthlyLimitUSD: 20, HourlyImportLimit: 10})
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	return s, a
}
func sessionFor(t *testing.T, s *Service, a auth.CurrentUser) Session {
	t.Helper()
	v, e := s.CreateSession(context.Background(), a, "app", "catalogue")
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func proposalFor(t *testing.T, s *Service, a auth.CurrentUser) Proposal {
	t.Helper()
	sess := sessionFor(t, s, a)
	turn, e := s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "Import Jollof rice 2500"})
	if e != nil {
		t.Fatal(e)
	}
	if turn.Proposal == nil {
		t.Fatal("missing proposal")
	}
	return *turn.Proposal
}
func status(t *testing.T, err error, want int) {
	t.Helper()
	var api httperror.APIError
	if !errors.As(err, &api) || api.StatusCode != want {
		t.Fatalf("want %d, got %v", want, err)
	}
}
func TestMockReviewApplyReimportAndAudit(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	p := proposalFor(t, s, a)
	var n int64
	s.db.Model(&core.Product{}).Count(&n)
	if n != 0 {
		t.Fatal("draft mutated catalogue")
	}
	got, err := s.Decide(ctx, a, p.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "applied" || string(got.Result) == "null" {
		t.Fatal("missing applied result")
	}
	for _, model := range []any{&core.Category{}, &core.Product{}, &core.Variant{}, &core.MerchantImportJob{}, &organization.AuditLog{}} {
		s.db.Model(model).Count(&n)
		expected := int64(1)
		if _, ok := model.(*organization.AuditLog); ok {
			expected = 2
		}
		if n != expected {
			t.Fatalf("%T count=%d", model, n)
		}
	}
	_, err = s.Decide(ctx, a, p.ID, nil, true)
	status(t, err, 409)
	p2 := proposalFor(t, s, a)
	if _, err = s.Decide(ctx, a, p2.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	s.db.Model(&core.Product{}).Count(&n)
	if n != 1 {
		t.Fatal("reimport duplicated products")
	}
	usage, err := s.Usage(ctx, a)
	if err != nil || usage["month_cost_usd"].(float64) != 0 {
		t.Fatalf("mock usage %v %v", usage, err)
	}
}
func TestDecisionsCheckPermissionTenantOwnerAndExpiry(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	p := proposalFor(t, s, a)
	viewer := a
	viewer.Role = authz.Viewer
	_, err := s.Decide(ctx, viewer, p.ID, nil, true)
	status(t, err, 403)
	foreign := a
	foreign.OrganizationID = uuid.New()
	_, err = s.Decide(ctx, foreign, p.ID, nil, true)
	status(t, err, 404)
	other := a
	other.ID = uuid.New()
	other.Role = authz.StoreManager
	_, err = s.Proposal(ctx, other, p.ID)
	status(t, err, 404)
	if _, err = s.Messages(ctx, other, p.SessionID); err == nil {
		t.Fatal("foreign user read messages")
	}
	got, err := s.Decide(ctx, a, p.ID, nil, false)
	if err != nil || got.Status != "rejected" {
		t.Fatalf("reject %v %v", got, err)
	}
	var n int64
	s.db.Model(&organization.AuditLog{}).Where("action = ?", "assistant_proposal_rejected").Count(&n)
	if n != 1 {
		t.Fatal("missing rejection audit")
	}
	expired := proposalFor(t, s, a)
	s.db.Model(&Proposal{}).Where("id = ?", expired.ID).Update("expires_at", s.now().Add(-time.Second))
	_, err = s.Decide(ctx, a, expired.ID, nil, true)
	status(t, err, 409)
	got, err = s.Proposal(ctx, a, expired.ID)
	if err != nil || got.Status != "expired" {
		t.Fatal("expiry not persisted")
	}
}
func TestStoreScopeAndAdminReview(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	manager := a
	manager.ID = uuid.New()
	manager.Role = authz.StoreManager
	assigned := core.Store{ID: uuid.New(), OrganizationID: a.OrganizationID, Name: "Assigned", Code: "A", Status: "active", Metadata: "{}"}
	unassigned := assigned
	unassigned.ID = uuid.New()
	unassigned.Code = "B"
	if err := s.db.Create(&[]core.Store{assigned, unassigned}).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&core.StoreUserAssignment{ID: uuid.New(), OrganizationID: a.OrganizationID, UserID: manager.ID, StoreID: assigned.ID}).Error; err != nil {
		t.Fatal(err)
	}
	data, err := s.readTool(ctx, manager, "list_stores")
	if err != nil {
		t.Fatal(err)
	}
	wire := string(encoded(data))
	if !strings.Contains(wire, assigned.ID.String()) || strings.Contains(wire, unassigned.ID.String()) {
		t.Fatal("store read leaked scope")
	}
	qty := 1
	draft := MockDraft("NGN")
	draft.Inventory = []DraftInventory{{StoreID: unassigned.ID.String(), ProductKey: "jollof-rice", VariantName: "Regular", OnHand: &qty}}
	status(t, s.validateStores(ctx, manager, draft), 403)
	p := proposalFor(t, s, manager)
	_, err = s.Decide(ctx, manager, p.ID, nil, true)
	status(t, err, 403)
	// Org admin can explicitly review a proposal created by a scoped member.
	if _, err = s.Decide(ctx, a, p.ID, nil, true); err != nil {
		t.Fatal(err)
	}
}
func TestBudgetAndHourlyLimit(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	sess := sessionFor(t, s, a)
	s.options.HourlyImportLimit = 1
	proposalFor(t, s, a)
	_, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "import menu"})
	status(t, err, 429)
	s.options.HourlyImportLimit = 10
	s.db.Create(&Usage{ID: uuid.New(), OrganizationID: a.OrganizationID, UserID: a.ID, Feature: "chat", Model: "test", CostUSD: 20, Status: "ok", CreatedAt: s.now()})
	_, err = s.Chat(ctx, a, sess.ID, MessageInput{Text: "import menu"})
	status(t, err, 429)
}
func TestRoleRegistryAndDraftValidation(t *testing.T) {
	for _, tool := range Capabilities(authz.Viewer) {
		if tool.Mode == "write" {
			t.Fatal("viewer write tool")
		}
	}
	if len(Capabilities(authz.SupportAgent)) != 4 {
		t.Fatal("support received unauthorized tools")
	}
	if len(Capabilities(authz.StoreManager)) != 14 {
		t.Fatal("manager capabilities")
	}
	d := MockDraft("NGN")
	input, err := d.Convert(authz.MerchantAdmin, "USD", true)
	if err != nil || input.Products[0].Variants[0].PriceMinor != 250000 {
		t.Fatalf("convert %v", err)
	}
	d.Products[0].Variants[0].PriceMinor = nil
	d.Products[0].Confidence = "low"
	if _, err = d.Convert(authz.MerchantAdmin, "NGN", false); err != nil {
		t.Fatal(err)
	}
	_, err = d.Convert(authz.MerchantAdmin, "NGN", true)
	status(t, err, 400)
	d = MockDraft("NGN")
	d.Products = append(d.Products, d.Products[0])
	_, err = d.Convert(authz.MerchantAdmin, "NGN", true)
	status(t, err, 400)
	d = MockDraft("NGN")
	d.Products[0].CategoryKey = "missing"
	_, err = d.Convert(authz.MerchantAdmin, "NGN", true)
	status(t, err, 400)
	_, err = DecodeDraft([]byte(`{"currency":"NGN","unexpected":true}`))
	status(t, err, 400)
	_, err = DecodeDraft([]byte(`{} {}`))
	status(t, err, 400)
	d = MockDraft("NGN")
	qty := 1
	d.Inventory = []DraftInventory{{StoreID: uuid.NewString(), ProductKey: "jollof-rice", VariantName: "Regular", OnHand: &qty}}
	_, err = d.Convert(authz.Viewer, "NGN", false)
	status(t, err, 403)
}
func upload(name string, b []byte) Attachment {
	return Attachment{Name: name, Data: base64.StdEncoding.EncodeToString(b)}
}
func office(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range entries {
		w, e := z.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		w.Write([]byte(s))
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestUploadsMagicLimitsOfficeAndMetadata(t *testing.T) {
	cases := []struct {
		name string
		b    []byte
		mime string
	}{
		{"fake.txt", []byte{255, 216, 255, 0}, "image/jpeg"},
		{"fake.txt", []byte{137, 80, 78, 71, 13, 10, 26, 10}, "image/png"},
		{"fake.txt", []byte("RIFF0000WEBP"), "image/webp"},
		{"menu.pdf", []byte("%PDF-1.7"), "application/pdf"},
		{"menu.csv", []byte("name,price\nRice,2500"), "text/csv"},
		{"menu.docx", office(t, map[string]string{"word/document.xml": `<w:document xmlns:w="word"><w:p><w:r><w:t>Rice 2500</w:t></w:r></w:p></w:document>`, "word/media/image.png": string([]byte{137, 80, 78, 71, 13, 10, 26, 10})}), "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"menu.xlsx", office(t, map[string]string{"xl/workbook.xml": "<workbook/>", "xl/sharedStrings.xml": "<sst><si><t>Rice</t></si></sst>", "xl/worksheets/sheet1.xml": `<worksheet><row><c r="A1" t="s"><v>0</v></c><c r="B1"><v>2500</v></c></row></worksheet>`}), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	}
	for _, tc := range cases {
		t.Run(tc.name+tc.mime, func(t *testing.T) {
			parts, meta, _, err := ValidateUploads([]Attachment{upload(tc.name, tc.b)})
			if err != nil || meta[0].MIME != tc.mime || len(parts) < 2 {
				t.Fatalf("%v %v", meta, err)
			}
			if strings.HasSuffix(tc.name, "xlsx") && !strings.Contains(parts[1].Text, "Rice") {
				t.Fatal("shared strings not extracted")
			}
		})
	}
	invalid := [][]Attachment{
		{upload("menu.png", []byte("not image"))},
		{upload("bad.csv", []byte{'a', 0, 'b'})},
		{upload("bad.csv", []byte{255, 254})},
		{{Name: "a.csv", Data: "%%%"}},
		{upload("a.zip", office(t, map[string]string{"file": "unknown"}))},
		{upload("a.docx", office(t, map[string]string{"word/document.xml": "<broken>"}))},
		{upload("big.csv", bytes.Repeat([]byte{'x'}, MaxUploadBytes+1))},
	}
	six := []Attachment{}
	for i := 0; i < 6; i++ {
		six = append(six, upload("a.csv", []byte("x")))
	}
	invalid = append(invalid, six)
	invalid = append(invalid, []Attachment{upload("a.csv", bytes.Repeat([]byte{'x'}, MaxUploadBytes/2+1)), upload("b.csv", bytes.Repeat([]byte{'x'}, MaxUploadBytes/2+1))})
	invalid = append(invalid, []Attachment{upload("bomb.docx", office(t, map[string]string{"word/document.xml": strings.Repeat("x", maxOfficeBytes+1)}))})
	for i, files := range invalid {
		if _, _, _, err := ValidateUploads(files); err == nil {
			t.Fatalf("invalid upload %d accepted", i)
		}
	}
	s, a := fixture(t)
	sess := sessionFor(t, s, a)
	turn, err := s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "import", Attachments: []Attachment{upload("private.csv", []byte("name,price\nRice,25"))}})
	if err != nil {
		t.Fatal(err)
	}
	wire := string(encoded(turn.Messages))
	if strings.Contains(wire, "data\"") || strings.Contains(wire, base64.StdEncoding.EncodeToString([]byte("name,price\nRice,25"))) {
		t.Fatal("file bytes persisted")
	}
}
func TestHTTPContract(t *testing.T) {
	s, a := fixture(t)
	app := fiber.New(fiber.Config{ErrorHandler: httperror.Handler, BodyLimit: 15 * 1024 * 1024})
	app.Use(func(c *fiber.Ctx) error { auth.SetCurrentUser(c, a); return c.Next() })
	NewHandler(s).Register(app.Group("/v1"))
	request := func(method, path, body string) (int, []byte) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, e := app.Test(req, -1)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, b
	}
	code, b := request(http.MethodGet, "/v1/assistant/capabilities", "")
	if code != 200 || !bytes.Contains(b, []byte(`"tools"`)) {
		t.Fatalf("capabilities: %s", b)
	}
	code, b = request(http.MethodPost, "/v1/assistant/sessions", `{"surface":"onboarding"}`)
	if code != 200 {
		t.Fatalf("session: %s", b)
	}
	var sessEnv struct{ Data Session }
	json.Unmarshal(b, &sessEnv)
	sess := sessEnv.Data
	code, b = request(http.MethodPost, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", `{"text":"import menu"}`)
	if code != 200 {
		t.Fatalf("message: %s", b)
	}
	var turnEnv struct{ Data Turn }
	json.Unmarshal(b, &turnEnv)
	turn := turnEnv.Data
	if turn.Proposal == nil || len(turn.Messages) != 2 {
		t.Fatal("invalid turn contract")
	}
	code, b = request(http.MethodPost, "/v1/assistant/proposals/"+turn.Proposal.ID.String()+"/apply", `{}`)
	if code != 200 || !bytes.Contains(b, []byte(`"result"`)) {
		t.Fatalf("apply: %s", b)
	}
	code, b = request(http.MethodGet, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", "")
	if code != 200 || !bytes.HasPrefix(b, []byte(`{"data":[`)) {
		t.Fatalf("messages: %s", b)
	}
	code, b = request(http.MethodPost, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", `{"text":"refund order","page":"/orders"}`)
	if code != 200 || !bytes.Contains(b, []byte(`"actions":[{"label":"Open orders","href":"/orders"}]`)) {
		t.Fatalf("actions contract: %d %s", code, b)
	}
	code, b = request(http.MethodGet, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", "")
	if code != 200 || !bytes.Contains(b, []byte(`"href":"/orders"`)) {
		t.Fatalf("persisted actions: %s", b)
	}
	code, b = request(http.MethodPost, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", string(encoded(map[string]any{"text": "hello", "page": strings.Repeat("x", 201)})))
	if code != 400 {
		t.Fatalf("page contract: %d %s", code, b)
	}
	s.options.MonthlyLimitUSD = 0
	code, b = request(http.MethodPost, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", `{"text":"import menu"}`)
	if code != 429 {
		t.Fatalf("expected budget 429: %d %s", code, b)
	}
}

// fakeProvider exercises model tool orchestration without opening sockets.
type fakeProvider struct {
	requests  []provider.ChatRequest
	responses []provider.ChatResponse
}

func (f *fakeProvider) Name() string  { return "fake" }
func (f *fakeProvider) Model() string { return "fake" }
func (f *fakeProvider) Complete(_ context.Context, r provider.ChatRequest) (provider.ChatResponse, error) {
	f.requests = append(f.requests, r)
	if len(f.responses) == 0 {
		return provider.ChatResponse{}, errors.New("no response")
	}
	v := f.responses[0]
	f.responses = f.responses[1:]
	return v, nil
}
func TestLiveToolOrchestrationAndExtraction(t *testing.T) {
	s, a := fixture(t)
	s.options.Mock = false
	f := &fakeProvider{responses: []provider.ChatResponse{
		{Message: provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "c1", Type: "function", Function: provider.ToolCallFunction{Name: "list_stores"}}}}, Usage: provider.Usage{CostUSD: 0.01}},
		{Message: provider.Message{Role: "assistant", Content: "No stores yet."}, Usage: provider.Usage{CostUSD: 0.01}},
	}}
	s.chat = f
	sess := sessionFor(t, s, a)
	turn, err := s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "What stores are available?"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Messages[1].Content != "No stores yet." || len(f.requests) != 2 || len(f.requests[0].Tools) != 21 {
		t.Fatal("tool loop did not run")
	}
	last := f.requests[1].Messages[len(f.requests[1].Messages)-1]
	if last.Role != "tool" || last.ToolCallID != "c1" {
		t.Fatal("tool result not linked")
	}
	extract := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: string(encoded(MockDraft("NGN")))}, Usage: provider.Usage{CostUSD: 0.02}}}}
	s.extractor = extract
	turn, err = s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "import menu", Attachments: []Attachment{upload("menu.pdf", []byte("%PDF-1.7"))}})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Proposal == nil || extract.requests[0].ResponseFormat["type"] != "json_schema" {
		t.Fatal("missing schema proposal")
	}
}

func TestApplyEditedDraftInventoryAndAuditRollback(t *testing.T) {
	s, a := fixture(t)
	ctx := context.Background()
	p := proposalFor(t, s, a)
	store := core.Store{ID: uuid.New(), OrganizationID: a.OrganizationID, Name: "Store", Code: "S", Status: "active", Metadata: "{}"}
	if err := s.db.Create(&store).Error; err != nil {
		t.Fatal(err)
	}
	edited := MockDraft("NGN")
	price := int64(12345)
	qty := 12
	edited.Products[0].Variants[0].PriceMinor = &price
	edited.Inventory = []DraftInventory{{StoreID: store.ID.String(), ProductKey: "jollof-rice", VariantName: "Regular", OnHand: &qty}}
	invalid := edited
	invalid.Inventory = []DraftInventory{{StoreID: uuid.NewString(), ProductKey: "jollof-rice", VariantName: "Regular", OnHand: &qty}}
	_, err := s.Decide(ctx, a, p.ID, encoded(invalid), true)
	status(t, err, 404)
	got, err := s.Proposal(ctx, a, p.ID)
	if err != nil || got.Status != "pending" {
		t.Fatal("invalid edit changed proposal")
	}
	if _, err = s.Decide(ctx, a, p.ID, encoded(edited), true); err != nil {
		t.Fatal(err)
	}
	var level core.InventoryLevel
	if err := s.db.First(&level).Error; err != nil || level.OnHand != qty || level.StoreID != store.ID {
		t.Fatalf("inventory %v %v", level, err)
	}
	var variant core.Variant
	s.db.First(&variant)
	if variant.PriceMinor != price {
		t.Fatal("edited price not used")
	}
	// Fail the existing audit facility; the entire application must roll back.
	p2 := proposalFor(t, s, a)
	edited = MockDraft("NGN")
	edited.Products[0].Name = "New product"
	const callback = "assistant_test_fail_audit"
	if err := s.db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_logs" {
			tx.AddError(errors.New("fixture audit unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Decide(ctx, a, p2.ID, encoded(edited), true)
	if err == nil {
		t.Fatal("audit failure ignored")
	}
	s.db.Callback().Create().Remove(callback)
	got, err = s.Proposal(ctx, a, p2.ID)
	if err != nil || got.Status != "pending" {
		t.Fatal("failed transaction changed proposal")
	}
	var n int64
	s.db.Model(&core.Product{}).Count(&n)
	if n != 1 {
		t.Fatal("audit failure did not roll back catalogue")
	}
	s.db.Model(&core.MerchantImportJob{}).Count(&n)
	if n != 1 {
		t.Fatal("audit failure did not roll back job")
	}
}
func TestProviderReservationUnknownCostAndRoleToolRefusal(t *testing.T) {
	s, a := fixture(t)
	s.options.Mock = false
	s.options.RequestReserveUSD = 20 // reserve the whole budget so unknown cost exhausts it
	ctx := context.Background()
	sess := sessionFor(t, s, a)
	s.chat = &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: "Hello"}}}}
	if _, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Chat(ctx, a, sess.ID, MessageInput{Text: "hello again"})
	status(t, err, 429)
	var usage Usage
	s.db.First(&usage)
	if usage.Status != "cost_unknown" || usage.CostUSD != 20 {
		t.Fatal("unpriced completion was free")
	}
	s2, viewer := fixture(t)
	viewer.Role = authz.Viewer
	s2.options.Mock = false
	f := &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{ToolCalls: []provider.ToolCall{{Function: provider.ToolCallFunction{Name: "draft_catalogue_import"}}}}, Usage: provider.Usage{CostUSD: 0.01}}, {Message: provider.Message{Content: "You do not have permission."}, Usage: provider.Usage{CostKnown: true}}}}
	s2.chat = f
	session := sessionFor(t, s2, viewer)
	_, err = s2.Chat(ctx, viewer, session.ID, MessageInput{Text: "help with a menu"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range f.requests[0].Tools {
		if tool.Function.Name == "draft_catalogue_import" {
			t.Fatal("write tool sent for viewer")
		}
	}
}

func TestTokenFallbackSettlesUsageAndFullSizeHTTPUpload(t *testing.T) {
	s, a := fixture(t)
	s.options.Mock = false
	s.extractor = &fakeProvider{responses: []provider.ChatResponse{{Message: provider.Message{Content: string(encoded(MockDraft("NGN")))}, Usage: provider.Usage{InputTokens: 1000, OutputTokens: 100}}}}
	sess := sessionFor(t, s, a)
	if _, err := s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "import menu"}); err != nil {
		t.Fatal(err)
	}
	var usage Usage
	s.db.First(&usage)
	if usage.Status != "estimated" || usage.CostUSD < 0.0225 || usage.CostUSD > 0.022501 {
		t.Fatalf("incorrect estimate: %+v", usage)
	}
	// Exercise Fiber's base64 request allowance with the full 10 MiB decoded file limit.
	s.options.Mock = true
	app := fiber.New(fiber.Config{ErrorHandler: httperror.Handler, BodyLimit: 15 * 1024 * 1024})
	app.Use(func(c *fiber.Ctx) error { auth.SetCurrentUser(c, a); return c.Next() })
	NewHandler(s).Register(app.Group("/v1"))
	b := bytes.Repeat([]byte{'x'}, MaxUploadBytes)
	copy(b, []byte{137, 80, 78, 71, 13, 10, 26, 10})
	body := encoded(MessageInput{Text: "import", Attachments: []Attachment{upload("menu.png", b)}})
	req := httptest.NewRequest(http.MethodPost, "/v1/assistant/sessions/"+sess.ID.String()+"/messages", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("full-size upload failed: %d %s", res.StatusCode, raw)
	}
}

func TestRejectedProviderCallReleasesBoundedReservation(t *testing.T) {
	s, a := fixture(t)
	s.options.Mock = false
	s.options.RequestReserveUSD = 1
	sess := sessionFor(t, s, a)
	s.chat = &failingProvider{err: &provider.StatusError{Status: 400, Detail: "invalid_request_error: bad input"}}
	_, err := s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "hello"})
	status(t, err, 502)
	var usage Usage
	s.db.First(&usage)
	if usage.Status != "failed" || usage.CostUSD != 0 {
		t.Fatalf("rejected call should be free: %+v", usage)
	}
	s.chat = &failingProvider{err: &provider.StatusError{Status: 503}}
	_, err = s.Chat(context.Background(), a, sess.ID, MessageInput{Text: "hello"})
	status(t, err, 502)
	var total float64
	s.db.Model(&Usage{}).Select("COALESCE(SUM(cost_usd),0)").Scan(&total)
	if total != 1 {
		t.Fatalf("ambiguous failure should retain only the bounded reservation, got %v", total)
	}
}

type failingProvider struct{ err error }

func (f *failingProvider) Name() string  { return "failing" }
func (f *failingProvider) Model() string { return "failing" }
func (f *failingProvider) Complete(context.Context, provider.ChatRequest) (provider.ChatResponse, error) {
	return provider.ChatResponse{}, f.err
}

func TestNormalizePricesAndImportIntent(t *testing.T) {
	ngn, usd, jpy := 3500.0, 12.5, 900.0
	d := Draft{Currency: "NGN", Products: []DraftProduct{{Variants: []DraftVariant{{Name: "Regular", Price: &ngn}, {Name: "US", Price: &usd, Currency: "USD"}, {Name: "JP", Price: &jpy, Currency: "JPY"}}}}}
	d.NormalizePrices("NGN")
	got := []int64{*d.Products[0].Variants[0].PriceMinor, *d.Products[0].Variants[1].PriceMinor, *d.Products[0].Variants[2].PriceMinor}
	if got[0] != 350000 || got[1] != 1250 || got[2] != 900 || d.Products[0].Variants[0].Price != nil {
		t.Fatalf("unexpected minor prices %v", got)
	}
	for text, want := range map[string]bool{"Add Jollof Rice for 3500": true, "add chapman 2000 under drinks": true, "What sold best last week?": false, "add a note": false} {
		if wantsImport(MessageInput{Text: text}) != want {
			t.Fatalf("wantsImport(%q) != %v", text, want)
		}
	}
}

func TestMergeEditsLimitsReviewerChanges(t *testing.T) {
	store, variant, other := uuid.New(), uuid.New(), uuid.New()
	base, _ := json.Marshal(StockDraft{Adjustments: []StockChange{{StoreID: store, VariantID: variant, ProductName: "Rice", CurrentOnHand: 3, NewOnHand: 40, Reason: "Restock"}}})
	edited, _ := json.Marshal(StockDraft{Adjustments: []StockChange{{StoreID: store, VariantID: variant, ProductName: "Tampered", CurrentOnHand: 99, NewOnHand: 25, Reason: "Weekend"}}})
	merged, err := mergeEdits("inventory_adjust", base, edited)
	if err != nil {
		t.Fatal(err)
	}
	var got StockDraft
	json.Unmarshal(merged, &got)
	if row := got.Adjustments[0]; row.NewOnHand != 25 || row.Reason != "Weekend" || row.ProductName != "Rice" || row.CurrentOnHand != 3 {
		t.Fatalf("only new_on_hand and reason may change: %+v", row)
	}
	added, _ := json.Marshal(StockDraft{Adjustments: []StockChange{{StoreID: store, VariantID: other, NewOnHand: 5}}})
	if _, err := mergeEdits("inventory_adjust", base, added); err == nil {
		t.Fatal("added row accepted")
	}
	hoursBase, _ := json.Marshal(HoursDraft{StoreID: store, Hours: []Hours{{DayOfWeek: 1, OpensAt: "09:00", ClosesAt: "17:00"}}})
	moved, _ := json.Marshal(HoursDraft{StoreID: other, Hours: []Hours{{DayOfWeek: 1, OpensAt: "08:00", ClosesAt: "22:00"}}})
	if _, err := mergeEdits("store_hours_update", hoursBase, moved); err == nil {
		t.Fatal("store change accepted")
	}
}

func TestNormalizeTimeAndHours(t *testing.T) {
	for in, want := range map[string]string{"8am": "08:00", "10pm": "22:00", "8:30 pm": "20:30", "12am": "00:00", "12pm": "12:00", "0800": "08:00", "20:00": "20:00", "noon": "12:00"} {
		if got := normalizeTime(in); got != want {
			t.Fatalf("normalizeTime(%q) = %q, want %q", in, got, want)
		}
	}
	hours := normalizeHours([]Hours{{DayOfWeek: 6, OpensAt: "8am", ClosesAt: "10pm"}, {DayOfWeek: 0, Closed: true}})
	if err := validateHours(hours); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureCategoriesAddsMissing(t *testing.T) {
	d := Draft{Categories: []DraftCategory{{"drinks", "Drinks"}}, Products: []DraftProduct{{Name: "Jollof", CategoryKey: "main-dishes"}, {Name: "Puff", CategoryKey: ""}, {Name: "Chapman", CategoryKey: "drinks"}}}
	d.EnsureCategories()
	if len(d.Categories) != 3 || d.Categories[1].Name != "Main dishes" || d.Products[1].CategoryKey != "other" {
		t.Fatalf("unexpected categories %+v", d.Categories)
	}
}

func TestRefusalOnlyForRequests(t *testing.T) {
	for text, refused := range map[string]bool{
		"Refund order ZC-1234":                                            true,
		"Please publish this experience":                                  true,
		"Can you activate it on my WhatsApp number?":                      true,
		"Change Ada's role to store manager":                              false,
		"Draft a new experience for Flow Studio.\nMode: guided_questions": false,
		"When a customer wants to cancel, hand them to staff":             false,
		"How do I publish an experience?":                                 false,
		"Add Jollof Rice for 3500":                                        false,
	} {
		msg, _ := refusal(text)
		if (msg != "") != refused {
			t.Fatalf("refusal(%q) = %q, want refused=%v", text, msg, refused)
		}
	}
}

func TestRefusalKeepsMenuUploads(t *testing.T) {
	for text, refused := range map[string]bool{"upload it": true, "change channel default": true, "upload my menu": false, "Upload my menu photo please": false} {
		if msg, _ := refusal(text); (msg != "") != refused {
			t.Fatalf("refusal(%q) refused=%v", text, msg != "")
		}
	}
}
