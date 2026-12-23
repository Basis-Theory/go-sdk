package integration

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	basistheory "github.com/Basis-Theory/go-sdk/v9"
	"github.com/google/uuid"

	basistheoryclient "github.com/Basis-Theory/go-sdk/v9/client"
	"github.com/Basis-Theory/go-sdk/v9/option"
)

func TestTenantSelf(t *testing.T) {
	client := NewManagementClient()

	response, _ := client.Tenants.Self.Get(
		context.TODO(),
	)

	if response.Name == nil || *response.Name != `SDK Integration Tests` {
		t.Errorf("Expected SDK Integration Tests. Got %s", *response.Name)
	}
}

func TestTokenCrud(t *testing.T) {
	client := NewPrivateClient()
	manageClient := NewManagementClient()

	// Create Token
	createCardNumber := "6011000990139424"
	tokenId := CreateToken(t, client, createCardNumber)
	GetAndValidateCardNumber(t, client, tokenId, createCardNumber)

	// Update Token
	updateCardNumber := "4242424242424242"
	UpdateToken(t, client, tokenId, updateCardNumber)
	GetAndValidateCardNumber(t, client, tokenId, updateCardNumber)

	// Create Application
	applicationId := CreateApplication(t, manageClient)

	// Create Proxy
	// Missing ability to call proxies from SDK
	// The definition is missing from the Basis Theory OpenApi specs
	CreateProxy(t, manageClient, applicationId)

	// Reactors
	reactorId := CreateReactor(t, manageClient, applicationId)
	React(t, client, reactorId)

	// Delete Token
	DeleteToken(t, client, tokenId)
	EnsureTokenDeleted(t, client, tokenId)
}

func TestIdempotencyHeader(t *testing.T) {
	client := NewPrivateClient()
	key := option.WithIdempotencyKey(StringPtr(uuid.NewString()))
	card := map[string]interface{}{
		"number":           "6011000990139424",
		"expiration_month": 12,
		"expiration_year":  2030,
		"cvc":              "123",
	}
	request := &basistheory.CreateTokenRequest{
		Type:             StringPtr("card"),
		Data:             card,
		DeduplicateToken: BoolPtr(false),
	}

	token, err := client.Tokens.Create(context.TODO(), request, key)
	if err != nil {
		t.Fatalf("Failed to create token: %T", err)
	}
	if token.GetID() == nil || *token.ID == "" {
		t.Fatal("Expected a token ID")
	}
	tokenId := *token.ID
	t.Cleanup(func() {
		CleanupToken(t, client, tokenId)
	})

	replay, err := client.Tokens.Create(context.TODO(), request, key)
	if err != nil {
		t.Fatalf("Failed to replay identical token request: %T", err)
	}
	if replay.GetID() == nil || *replay.ID == "" {
		t.Fatal("Expected a token ID on replay")
	}
	if *replay.ID != tokenId {
		CleanupToken(t, client, *replay.ID)
		t.Fatal("Expected identical replay to return the original token ID")
	}

	card["number"] = "4242424242424242"
	changed, err := client.Tokens.Create(context.TODO(), request, key)
	if err == nil {
		if changed.GetID() != nil && *changed.ID != "" && *changed.ID != tokenId {
			CleanupToken(t, client, *changed.ID)
		}
		t.Fatal("Expected the changed token request to be rejected")
	}
	var conflict *basistheory.ConflictError
	if !errors.As(err, &conflict) || conflict.StatusCode != http.StatusConflict {
		t.Fatalf("Expected HTTP 409 for the changed token request. Got %T", err)
	}
	if DerefString(conflict.Body.GetTitle()) != "Idempotency Key Reuse" {
		t.Fatal("Expected an Idempotency Key Reuse conflict for the changed token request")
	}
}

func TestTokenDeduplication(t *testing.T) {
	client := NewPrivateClient()
	request := &basistheory.CreateTokenRequest{
		Type:                  StringPtr("token"),
		Data:                  "Sensitive Value " + uuid.NewString(),
		FingerprintExpression: StringPtr("{{ data }}"),
		DeduplicateToken:      BoolPtr(true),
	}

	token, err := client.Tokens.Create(context.TODO(), request)
	FailIfError(t, "Failed to create token", err)
	tokenId := *token.ID
	t.Cleanup(func() {
		CleanupToken(t, client, tokenId)
	})

	duplicate, err := client.Tokens.Create(context.TODO(), request)
	FailIfError(t, "Failed to create duplicate token", err)

	if *duplicate.ID != tokenId {
		t.Errorf("Expected duplicate token id to be %s but was %s", tokenId, *duplicate.ID)
	}
}

func TestListV2PaginationWithIteration(t *testing.T) {
	client := NewPrivateClient()

	pageSize := 3
	page, err := client.Tokens.ListV2(
		context.TODO(),
		&basistheory.TokensListV2Request{
			Start: nil,
			Size:  IntPtr(pageSize),
		},
	)
	FailIfError(t, "Unable to list tokens", err)

	count := 0
	iter := page.Iterator()
	for iter.Next(context.TODO()) {
		count++
		if count > pageSize {
			break
		}
	}
	if count <= pageSize {
		t.Errorf("Expected at least %d tokens. Got %d", pageSize, count)
	}
}

func TestWebhooks(t *testing.T) {
	client := NewManagementClient()

	url := "https://echo.flock-dev.com/" + uuid.NewString()
	webhookId := CreateWebhook(t, client, url)

	GetWebhookAssertUrl(t, client, webhookId, url)

	time.Sleep(2 * time.Second) // Required to avoid error `The webhook subscription is undergoing another concurrent operation. Please wait a few seconds, then try again.`

	updateUrl := "https://echo.flock-dev.com/" + uuid.NewString()
	UpdateWebhook(t, client, webhookId, updateUrl)

	GetWebhookAssertUrl(t, client, webhookId, updateUrl)

	time.Sleep(2 * time.Second) // Required to avoid error `The webhook subscription is undergoing another concurrent operation. Please wait a few seconds, then try again.`

	DeleteWebhook(t, client, webhookId)

	_, err := client.Webhooks.Get(
		context.TODO(),
		webhookId)
	if err == nil {
		t.Errorf("Expected error when trying to get a webhook that doesn't exist")
	}
	var notFoundError basistheory.NotFoundError
	if errors.As(err, &notFoundError) {
		t.Errorf("Expected error to be Not Found")
	}
}

func TestClientEncryptionKeysLifecycle(t *testing.T) {
	client := NewManagementClient()

	key, err := client.Keys.Create(
		context.TODO(),
		&basistheory.ClientEncryptionKeyRequest{},
	)
	FailIfError(t, "Failed to create key", err)

	if key.KeyID == nil {
		t.Fatalf("Expected key ID to be defined")
	}
	if key.PublicKeyPem == nil {
		t.Fatalf("Expected public key PEM to be defined")
	}

	retrievedKey, err := client.Keys.Get(
		context.TODO(),
		*key.KeyID,
	)
	FailIfError(t, "Failed to get key", err)

	if retrievedKey.KeyID == nil || *retrievedKey.KeyID != *key.KeyID {
		t.Fatalf("Expected retrieved key ID to match created key ID")
	}
	if retrievedKey.ExpiresAt == nil {
		t.Fatalf("Expected expires at to be defined")
	}

	err = client.Keys.Delete(
		context.TODO(),
		*key.KeyID,
	)
	FailIfError(t, "Failed to delete key", err)

	_, err = client.Keys.Get(
		context.TODO(),
		*key.KeyID,
	)
	if err == nil {
		t.Fatalf("Expected error when trying to get a key that doesn't exist")
	}
	var notFoundError *basistheory.NotFoundError
	if !errors.As(err, &notFoundError) {
		t.Errorf("Expected error to be Not Found. Got %v", err)
	}
}

func TestTokenizeBasic(t *testing.T) {
	client := NewPrivateClient()

	response, err := client.Tokens.Tokenize(
		context.TODO(),
		map[string]interface{}{
			"first_name": "John",
			"last_name":  "Doe",
		},
	)
	FailIfError(t, "Failed to tokenize", err)

	actual := AsMap(t, "tokenize response", response)
	AssertTokenized(t, client, "first_name", actual["first_name"])
	AssertTokenized(t, client, "last_name", actual["last_name"])
}

func TestTokenizeToken(t *testing.T) {
	client := NewPrivateClient()

	response, err := client.Tokens.Tokenize(
		context.TODO(),
		map[string]interface{}{
			"type": "token",
			"data": "Sensitive Value " + uuid.NewString(),
			"metadata": map[string]interface{}{
				"nonSensitive": "Non-Sensitive Value",
			},
			"search_indexes": []interface{}{
				"{{ data }}",
			},
			"fingerprint_expression": "{{ data }}",
		},
	)
	FailIfError(t, "Failed to tokenize", err)

	AssertTokenized(t, client, "token", response)
}

func TestTokenizeCard(t *testing.T) {
	client := NewPrivateClient()

	response, err := client.Tokens.Tokenize(
		context.TODO(),
		map[string]interface{}{
			"type": "card",
			"data": map[string]interface{}{
				"number":           "4242424242424242",
				"expiration_month": 12,
				"expiration_year":  2025,
				"cvc":              "123",
			},
			"metadata": map[string]interface{}{
				"nonSensitive": "Non-Sensitive Value",
			},
		},
	)
	FailIfError(t, "Failed to tokenize", err)

	AssertTokenized(t, client, "card", response)
}

func TestTokenizeArray(t *testing.T) {
	client := NewPrivateClient()

	response, err := client.Tokens.Tokenize(
		context.TODO(),
		[]interface{}{
			"John",
			"Doe",
			map[string]interface{}{
				"type": "card",
				"data": map[string]interface{}{
					"number":           "4242424242424242",
					"expiration_month": 12,
					"expiration_year":  2025,
					"cvc":              "123",
				},
				"metadata": map[string]interface{}{
					"nonSensitive": "Non-Sensitive Value",
				},
			},
			map[string]interface{}{
				"type": "token",
				"data": "Sensitive Value " + uuid.NewString(),
			},
		},
	)
	FailIfError(t, "Failed to tokenize", err)

	actual := AsSlice(t, "tokenize response", response, 4)
	AssertTokenized(t, client, "[0]", actual[0])
	AssertTokenized(t, client, "[1]", actual[1])
	AssertTokenized(t, client, "[2]", actual[2])
	AssertTokenized(t, client, "[3]", actual[3])
}

func TestTokenizeComposite(t *testing.T) {
	client := NewPrivateClient()

	response, err := client.Tokens.Tokenize(
		context.TODO(),
		map[string]interface{}{
			"first_name": "John",
			"last_name":  "Doe",
			"primary_card": map[string]interface{}{
				"type": "card",
				"data": map[string]interface{}{
					"number":           "4242424242424242",
					"expiration_month": 12,
					"expiration_year":  2025,
					"cvc":              "123",
				},
			},
			"sensitive_tags": []interface{}{
				"preferred",
				map[string]interface{}{
					"type": "token",
					"data": "vip",
				},
			},
		},
	)
	FailIfError(t, "Failed to tokenize", err)

	actual := AsMap(t, "tokenize response", response)
	AssertTokenized(t, client, "first_name", actual["first_name"])
	AssertTokenized(t, client, "last_name", actual["last_name"])
	AssertTokenized(t, client, "primary_card", actual["primary_card"])
	tags := AsSlice(t, "sensitive_tags", actual["sensitive_tags"], 2)
	AssertTokenized(t, client, "sensitive_tags[0]", tags[0])
	AssertTokenized(t, client, "sensitive_tags[1]", tags[1])
}

func TestDetokenizeSingle(t *testing.T) {
	client := NewPrivateClient()
	tokenId := CreateToken(t, client, "4242424242424242")

	response, err := client.Tokens.Detokenize(
		context.TODO(),
		map[string]interface{}{
			"card_number": "{{ " + tokenId + " | json: '$.number' }}",
		},
	)
	FailIfError(t, "Failed to detokenize", err)

	actual := AsMap(t, "detokenize response", response)
	if cardNumber, ok := actual["card_number"].(string); !ok || cardNumber != "4242424242424242" {
		t.Errorf("Expected card_number to be 4242424242424242. Got %v", actual["card_number"])
	}
}

func TestDetokenizeList(t *testing.T) {
	client := NewPrivateClient()
	expected := []string{"4242424242424242", "4111111111111111"}
	tokenId1 := CreateToken(t, client, expected[0])
	tokenId2 := CreateToken(t, client, expected[1])

	response, err := client.Tokens.Detokenize(
		context.TODO(),
		map[string]interface{}{
			"tokens": []interface{}{
				"{{ " + tokenId1 + "  }}",
				"{{ " + tokenId2 + "  }}",
			},
		},
	)
	FailIfError(t, "Failed to detokenize", err)

	actual := AsMap(t, "detokenize response", response)
	tokens := AsSlice(t, "tokens", actual["tokens"], len(expected))
	for i, expectedNumber := range expected {
		data := AsMap(t, "detokenized token", tokens[i])
		if number, ok := data["number"].(string); !ok || number != expectedNumber {
			t.Errorf("Expected tokens[%d].number to be %s. Got %v", i, expectedNumber, data["number"])
		}
	}
}

func TestBankAccountVerify(t *testing.T) {
	client := NewPrivateClient()

	token, err := client.Tokens.Create(
		context.TODO(),
		&basistheory.CreateTokenRequest{
			Type: StringPtr("bank"),
			Data: map[string]interface{}{
				"routing_number": "021000021",
				"account_number": "00001",
			},
		},
	)
	FailIfError(t, "Failed to create bank token", err)
	if token.ID == nil {
		t.Fatalf("Expected bank token ID to be defined")
	}
	tokenId := *token.ID
	t.Cleanup(func() {
		CleanupToken(t, client, tokenId)
	})

	actual, err := client.Enrichments.BankAccountVerify(
		context.TODO(),
		&basistheory.BankVerificationRequest{
			TokenID: tokenId,
		},
	)
	FailIfError(t, "Failed to verify bank account", err)

	if actual.Status == nil || *actual.Status != "enabled" {
		t.Errorf("Expected status to be enabled. Got %v", DerefString(actual.Status))
	}
}

func TestCreateTokenIntent(t *testing.T) {
	client := NewPrivateClient()

	tokenIntent, err := client.TokenIntents.Create(
		context.TODO(),
		&basistheory.CreateTokenIntentRequest{
			Type: "card",
			Data: map[string]interface{}{
				"number":           "4242424242424242",
				"expiration_month": 12,
				"expiration_year":  2025,
				"cvc":              "123",
			},
		},
	)
	FailIfError(t, "Failed to create token intent", err)
	if tokenIntent.ID == nil {
		t.Fatalf("Expected token intent ID to be defined")
	}
	tokenIntentId := *tokenIntent.ID
	t.Cleanup(func() {
		CleanupTokenIntent(t, client, tokenIntentId)
	})

	AssertUUID(t, "token intent id", tokenIntentId)
}

func TestGooglePay(t *testing.T) {
	client := NewPrivateTestTenantClient()

	_, err := client.GooglePay.Create(
		context.TODO(),
		&basistheory.GooglePayCreateRequest{
			GooglePaymentData: &basistheory.GooglePayMethodToken{
				Signature: StringPtr("MEQCIBnz8wKrUi3qrLSn6KSrTcNIo6YcOzrfre7X49S27MrKAiBMF70q7EHe0Bw8uva77pclggSiPMRTFRFl7TZILyACOQ=="),
				IntermediateSigningKey: &basistheory.IntermediateSigningKey{
					SignedKey:  StringPtr("{\"keyValue\":\"MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEnK9rrDl5FJalSwcoZD3qB5EYcA/sYVTH2Nbh6y/EZArFvvBRQA1eI3BIv1iZeCkBLd/A2nU1ve7xENoPOfp7+Q\\u003d\\u003d\",\"keyExpiration\":\"1737724267469\"}"),
					Signatures: []string{"MEQCIHugFzQtVBVNizwkMhG/POcZAmRRXyeiZpt3aFwBzt5cAiBSOY4pfT4tQGWzZjkldbYkpBwWGpSasxRmlt7XPNOaLQ=="},
				},
				ProtocolVersion: StringPtr("ECv2"),
				SignedMessage:   StringPtr("{\"encryptedMessage\":\"XURDnvPAIhAKT9rARBV9RT0/yVTesT/w0UniXCJflwu2TkE54UnP7ZmWBo0gKjTJIU3j8D1Rntw2Ywr2UDLbZor+UoeZltzZOAv6iAR4MfvCLSzlh3HcjechwqZM8oxSF2iZoD2XrNqOgaYbOY1EaYoLx1JpftZDuTqSDLYa+szsoPjAUgzBO5TJZTDIa3zDNAdK3UtAPwutL1M4pTyuFhUKOC12J3RzZdaGFANbKSc8vdfqnR1hqsvsEt1sWPf2O3yty91klSA7FDckvwlKfRoNyQMDhaDkEvYUi75uxcjCRHE0Jjbj61bZriSTXiG2KWNF2OKpz7l61kgPJxCpK7A7TV3P4pBLwW7DYbRusO6FupLehxOZl9nBpVfApytCZGjaSXT7QfPpxdBv8j2VfKsodOf/dwv2Thrra9a6ZzFWsUz4l7Jbr4MCBLhXH4lSuxKrlA2Rf/CVPTgz8b88cYpEDZyqLJxDstwy74/Nl7Mjc4V7thzmdskAeYSuZXKXyyeo3BHqkguRkeagEwuHiZoem2V4W2qWOF8hYn14KY3cXXNcVA\\u003d\\u003d\",\"ephemeralPublicKey\":\"BHBDKlM3tik4o9leEkHu+875bHbORaCK7dDeXFCRmv4bzWJw/4bsvtBtaBH3SW5JXkE/6pkRYAtjFzQmHMRQYvc\\u003d\",\"tag\":\"Hle3Oafx5sfUc3U3sCQgV0tRPhCAvPlVLYiqvbPyTYY\\u003d\"}"),
			},
		},
	)
	if err == nil {
		t.Fatalf("Expected error when creating a Google Pay token with an undecryptable payload")
	}
	var unprocessableEntityError *basistheory.UnprocessableEntityError
	if !errors.As(err, &unprocessableEntityError) {
		t.Fatalf("Expected error to be Unprocessable Entity. Got %v", err)
	}
	if unprocessableEntityError.Body == nil || unprocessableEntityError.Body.Detail == nil {
		t.Fatalf("Expected error detail to be defined. Got %v", err)
	}
	detail := *unprocessableEntityError.Body.Detail
	if !strings.Contains(detail, "Failed to decrypt Google payment request") &&
		!strings.Contains(detail, "Failed to process the Google Pay token") {
		t.Errorf("The error detail does not contain an expected Google Pay processing-failure message. Got %s", detail)
	}
}

func TestDocumentsLifecycle(t *testing.T) {
	client := NewPrivateClient()

	documentContent := "This is a test document"
	uploaded, err := client.Documents.Upload(
		context.TODO(),
		&basistheory.DocumentsUploadRequest{
			Document: basistheory.NewFileParam(strings.NewReader(documentContent), "test_document.txt", "text/plain"),
			Request: &basistheory.CreateDocumentRequest{
				Metadata: map[string]*string{
					"description": StringPtr("Test document"),
					"source":      StringPtr("Go SDK test"),
				},
			},
		},
	)
	FailIfError(t, "Failed to upload document", err)
	if uploaded.ID == nil {
		t.Fatalf("Expected document ID to be defined")
	}
	documentId := *uploaded.ID
	t.Cleanup(func() {
		CleanupDocument(t, client, documentId)
	})

	document, err := client.Documents.Get(context.TODO(), documentId)
	FailIfError(t, "Failed to get document", err)
	if document.ID == nil || *document.ID != documentId {
		t.Errorf("Expected document id to be %s. Got %s", documentId, DerefString(document.ID))
	}
	if description := DerefString(document.Metadata["description"]); description != "Test document" {
		t.Errorf("Expected metadata description to be Test document. Got %s", description)
	}
	if source := DerefString(document.Metadata["source"]); source != "Go SDK test" {
		t.Errorf("Expected metadata source to be Go SDK test. Got %s", source)
	}
	if contentType := DerefString(document.ContentType); contentType != "text/plain" {
		t.Errorf("Expected content type to be text/plain. Got %s", contentType)
	}

	reader, err := client.Documents.Data.Get(context.TODO(), documentId)
	FailIfError(t, "Failed to get document data", err)
	data, err := io.ReadAll(reader)
	FailIfError(t, "Failed to read document data", err)
	if string(data) != documentContent {
		t.Errorf("Expected document data to be %q. Got %q", documentContent, string(data))
	}

	err = client.Documents.Delete(context.TODO(), documentId)
	FailIfError(t, "Failed to delete document", err)

	_, err = client.Documents.Get(context.TODO(), documentId)
	if err == nil {
		t.Fatalf("Expected error when trying to get a document that doesn't exist")
	}
	var notFoundError *basistheory.NotFoundError
	if !errors.As(err, &notFoundError) {
		t.Errorf("Expected error to be Not Found. Got %v", err)
	}
}

func TestProxyLifecycle(t *testing.T) {
	client := NewManagementClient()
	applicationId := CreateApplication(t, client)

	requestTransformCode := `
                module.exports = async function (req) {
                  // Do something with req.configuration.SERVICE_API_KEY

                  return {
                    headers: req.args.headers,
                    body: req.args.body
                  };
                };
            `
	responseTransformCode := `
                module.exports = async function (req) {
                  // Do something with 'req.configuration.SERVICE_API_KEY'

                  return {
                    headers: req.args.headers,
                    body: req.args.body
                  };
                };
            `

	proxy, err := client.Proxies.Create(
		context.TODO(),
		&basistheory.CreateProxyRequest{
			Name:           "(Deletable) go-SDK-" + uuid.NewString(),
			DestinationURL: "https://example.com/api",
			RequestTransform: &basistheory.ProxyTransform{
				Code: StringPtr(requestTransformCode),
			},
			ResponseTransform: &basistheory.ProxyTransform{
				Code: StringPtr(responseTransformCode),
			},
			Configuration: map[string]*string{
				"SERVICE_API_KEY": StringPtr("key_abcd134"),
			},
			Application: &basistheory.Application{
				ID: StringPtr(applicationId),
			},
			RequireAuth: BoolPtr(true),
		},
	)
	FailIfError(t, "Failed to create proxy", err)
	if proxy.ID == nil {
		t.Fatalf("Expected proxy ID to be defined")
	}
	proxyId := *proxy.ID
	t.Cleanup(func() {
		CleanupProxy(t, client, proxyId)
	})

	updatedProxy, err := client.Proxies.Update(
		context.TODO(),
		proxyId,
		&basistheory.UpdateProxyRequest{
			Name:           "(Deletable) go-SDK-" + uuid.NewString(),
			DestinationURL: "https://example.com/api",
			RequestTransform: &basistheory.ProxyTransform{
				Code: StringPtr(requestTransformCode),
			},
			ResponseTransform: &basistheory.ProxyTransform{
				Code: StringPtr(responseTransformCode),
			},
			Configuration: map[string]*string{
				"SERVICE_API_KEY": StringPtr("key_abcd134"),
			},
			Application: &basistheory.Application{
				ID: StringPtr(applicationId),
			},
			RequireAuth: BoolPtr(true),
		},
	)
	FailIfError(t, "Failed to update proxy", err)
	if updatedProxy.ID == nil || *updatedProxy.ID != proxyId {
		t.Errorf("Expected updated proxy id to be %s. Got %s", proxyId, DerefString(updatedProxy.ID))
	}

	err = client.Proxies.Patch(
		context.TODO(),
		proxyId,
		&basistheory.PatchProxyRequest{
			Name:           StringPtr("(Deletable) go-SDK-" + uuid.NewString()),
			DestinationURL: StringPtr("https://example.com/api"),
			Configuration: map[string]*string{
				"SERVICE_API_KEY": StringPtr("key_abcd134"),
			},
		},
	)
	FailIfError(t, "Failed to patch proxy", err)
}

func TestReactorCreateUpdatePatch(t *testing.T) {
	manageClient := NewManagementClient()
	applicationId := CreateApplication(t, manageClient)

	reactor, err := manageClient.Reactors.Create(
		context.TODO(),
		&basistheory.CreateReactorRequest{
			Name: "(Deletable) go-SDK-" + uuid.NewString(),
			Code: `module.exports = async function (req) {
            // Do something with req.configuration.SERVICE_API_KEY
            return {
                raw: {
                    foo: "bar"
                }
            };
        };`,
			Configuration: map[string]*string{
				"SERVICE_API_KEY": StringPtr("key_abcd1234"),
			},
			Application: &basistheory.Application{
				ID: StringPtr(applicationId),
			},
		},
	)
	FailIfError(t, "Failed to create reactor", err)
	if reactor.ID == nil {
		t.Fatalf("Expected reactor ID to be defined")
	}
	reactorId := *reactor.ID
	t.Cleanup(func() {
		CleanupReactor(t, manageClient, reactorId)
	})

	updatedReactor, err := manageClient.Reactors.Update(
		context.TODO(),
		reactorId,
		&basistheory.UpdateReactorRequest{
			Name: "(Deletable) go-SDK-" + uuid.NewString(),
			Code: `module.exports = async function (req) {
          // Do something with req.configuration.SERVICE_API_KEY

          return {
            raw: {
              foo: "bar",
              update: "updated"
            }
          };
        };`,
			Configuration: map[string]*string{
				"SERVICE_API_KEY": StringPtr("key_abcd1234"),
				"NEW_API_KEY":     StringPtr("key_new"),
			},
			Application: &basistheory.Application{
				ID: StringPtr(applicationId),
			},
		},
	)
	FailIfError(t, "Failed to update reactor", err)
	if updatedReactor.ID == nil || *updatedReactor.ID != reactorId {
		t.Errorf("Expected updated reactor id to be %s. Got %s", reactorId, DerefString(updatedReactor.ID))
	}

	err = manageClient.Reactors.Patch(
		context.TODO(),
		reactorId,
		&basistheory.PatchReactorRequest{
			Name: StringPtr("(Deletable) go-SDK-" + uuid.NewString()),
			Configuration: map[string]*string{
				"SERVICE_API_KEY": StringPtr("key_abcd1234"),
			},
		},
	)
	FailIfError(t, "Failed to patch reactor", err)

	client := NewPrivateClient()
	reactRequest := map[string]interface{}{
		"args": map[string]interface{}{
			"foo": "bar",
		},
	}

	reactResponse, err := client.Reactors.React(context.TODO(), reactorId, reactRequest)
	FailIfError(t, "Failed to react in Reactor", err)
	raw := AsMap(t, "react response raw", reactResponse.Raw)
	if foo, ok := raw["foo"].(string); !ok || foo != "bar" {
		t.Errorf("Expected raw.foo to be bar. Got %v", raw["foo"])
	}

	reactAsyncResponse, err := client.Reactors.ReactAsync(context.TODO(), reactorId, reactRequest)
	FailIfError(t, "Failed to react async in Reactor", err)
	if reactAsyncResponse.AsyncReactorRequestID == nil {
		t.Fatalf("Expected async reactor request ID to be defined")
	}
	requestId := *reactAsyncResponse.AsyncReactorRequestID

	completed := false
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		_, err = client.Reactors.Results.Get(context.TODO(), reactorId, requestId)
		if err == nil {
			completed = true
			break
		}
		var notFoundError *basistheory.NotFoundError
		if !errors.As(err, &notFoundError) {
			t.Fatalf("Failed to get async reactor result: %v", err)
		}
		time.Sleep(time.Second)
	}
	if !completed {
		t.Fatalf("Async reactor invocation did not complete within 30 seconds")
	}
}

func TestTokenCreateAndUpdate(t *testing.T) {
	client := NewPrivateClient()
	data := "Sensitive Value " + uuid.NewString()
	mask := "{{ data | reveal_last: 4 }}"
	metadata := map[string]*string{
		"nonSensitiveField": StringPtr("Non-Sensitive Value"),
	}
	searchIndexes := []string{"{{ data }}", "{{ data | last4 }}"}
	fingerprintExpression := "{{ data }}"

	token, err := client.Tokens.Create(
		context.TODO(),
		&basistheory.CreateTokenRequest{
			Type:                  StringPtr("token"),
			Data:                  data,
			Mask:                  mask,
			Containers:            []string{"/general/high/"},
			Metadata:              metadata,
			SearchIndexes:         searchIndexes,
			FingerprintExpression: StringPtr(fingerprintExpression),
			DeduplicateToken:      BoolPtr(false),
		},
	)
	FailIfError(t, "Failed to create token", err)
	if token.ID == nil {
		t.Fatalf("Expected token ID to be defined")
	}
	tokenId := *token.ID
	t.Cleanup(func() {
		CleanupToken(t, client, tokenId)
	})

	updatedToken, err := client.Tokens.Update(
		context.TODO(),
		tokenId,
		&basistheory.UpdateTokenRequest{
			Data:                  data,
			Mask:                  mask,
			Metadata:              metadata,
			SearchIndexes:         searchIndexes,
			FingerprintExpression: StringPtr(fingerprintExpression),
		},
	)
	FailIfError(t, "Failed to update token", err)

	if updatedToken.ID == nil || *updatedToken.ID != tokenId {
		t.Errorf("Expected updated token id to be %s. Got %s", tokenId, DerefString(updatedToken.ID))
	}
}

func TestCorrelationIdHeader(t *testing.T) {
	client := NewManagementClient()

	_, err := client.Tenants.Self.Get(
		context.TODO(),
		option.WithCorrelationID(StringPtr(uuid.NewString())),
	)
	FailIfError(t, "Failed to get tenant with correlation ID", err)
}

func CreateProxy(t *testing.T, manageClient *basistheoryclient.Client, applicationId string) string {
	response, err := manageClient.Proxies.Create(
		context.TODO(),
		&basistheory.CreateProxyRequest{
			Name:              "(Deletable) go-sdk-" + uuid.NewString(),
			DestinationURL:    "https://echo.basistheory.com",
			RequestReactorID:  nil,
			ResponseReactorID: nil,
			RequestTransform:  nil,
			ResponseTransform: nil,
			Application: &basistheory.Application{
				ID: StringPtr(applicationId),
			},
			Configuration: nil,
			RequireAuth:   nil,
		},
	)
	FailIfError(t, "Failed to create proxy", err)
	proxyId := *response.ID
	t.Cleanup(func() {
		CleanupProxy(t, manageClient, proxyId)
	})
	return proxyId
}

func NewManagementClient() *basistheoryclient.Client {
	client := basistheoryclient.NewClient(
		option.WithAPIKey(os.Getenv("BT_MGT_API_KEY")),
		option.WithBaseURL(os.Getenv("BT_API_URL")),
	)
	return client
}

// This management client can be used with a capturing proxy to inspect the requests
// Set the environment variable `HTTP_PROXY` to the proxy URL; ie `http://127.0.0.1:8008`
// This client will disable SSL verification to avoid self-signed (or unavailable) certs on the proxy
func NewManagementClientDebug() *basistheoryclient.Client {
	proxyURL, _ := url.Parse(os.Getenv("HTTP_PROXY"))
	client := basistheoryclient.NewClient(
		option.WithAPIKey(os.Getenv("BT_MGT_API_KEY")),
		option.WithBaseURL(os.Getenv("BT_API_URL")),
		option.WithHTTPClient(&http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			Proxy:           http.ProxyURL(proxyURL),
		}}),
	)
	return client
}

func NewPrivateClient() *basistheoryclient.Client {
	client := basistheoryclient.NewClient(
		option.WithAPIKey(os.Getenv("BT_PVT_API_KEY")),
		option.WithBaseURL(os.Getenv("BT_API_URL")),
	)
	return client
}

func NewPrivateTestTenantClient() *basistheoryclient.Client {
	client := basistheoryclient.NewClient(
		option.WithAPIKey(os.Getenv("BT_PVT_TEST_API_KEY")),
		option.WithBaseURL(os.Getenv("BT_API_URL")),
	)
	return client
}

func CreateToken(t *testing.T, client *basistheoryclient.Client, cardNumber string, opts ...option.IdempotentRequestOption) string {
	tokenCreatedResponse, err := client.Tokens.Create(
		context.TODO(),
		&basistheory.CreateTokenRequest{
			ID:   nil,
			Type: StringPtr("card"),
			Data: map[string]interface{}{
				"number":           cardNumber,
				"expiration_month": 4,
				"expiration_year":  2025,
				"cvc":              "123",
			},
			Metadata: map[string]*string{
				"customer_id": StringPtr("3181"),
			},
			SearchIndexes: []string{
				"{{ data.expiration_month }}", "{{ data.number | last4 }}",
			},
			FingerprintExpression: StringPtr("{{ data.number }}"),
			Mask: map[string]interface{}{
				"number": StringPtr("{{ data.number, reveal_last: 4 }}"),
				"cvc":    StringPtr("{{ data.cvc }}"),
			},
			DeduplicateToken: BoolPtr(false),
			ExpiresAt:        nil,
			Containers:       []string{"/pci/high/"},
		},
		opts...,
	)
	FailIfError(t, "Failed to create token", err)
	tokenId := *tokenCreatedResponse.ID
	t.Cleanup(func() {
		CleanupToken(t, client, tokenId)
	})
	return tokenId
}

func UpdateToken(t *testing.T, client *basistheoryclient.Client, tokenId string, updateCardNumber string) {
	_, err := client.Tokens.Update(
		context.TODO(),
		tokenId,
		&basistheory.UpdateTokenRequest{
			Data: map[string]interface{}{
				"number":           updateCardNumber,
				"expiration_month": 6,
				"expiration_year":  2026,
				"cvc":              "987",
			},
		},
	)
	FailIfError(t, "Failed to update token", err)
}

func DeleteToken(t *testing.T, client *basistheoryclient.Client, tokenId string) {
	err := client.Tokens.Delete(
		context.TODO(),
		tokenId,
	)
	FailIfError(t, "Failed to delete token", err)
}

// CleanupToken deletes a token without failing the test, so that a teardown
// failure neither masks the original failure nor leaves the resource orphaned.
func CleanupToken(t *testing.T, client *basistheoryclient.Client, tokenId string) {
	if err := client.Tokens.Delete(context.TODO(), tokenId); err != nil {
		t.Logf("Failed to clean up token %s: %v", tokenId, err)
	}
}

func EnsureTokenDeleted(t *testing.T, client *basistheoryclient.Client, tokenId string) {
	_, err := client.Tokens.Get(
		context.TODO(),
		tokenId)
	if err == nil {
		t.Errorf("Expected error when trying to get a token that doesn't exist")
	}
	var notFoundError *basistheory.NotFoundError
	if !errors.As(err, &notFoundError) {
		t.Errorf("Expected error to be Not Found. Got %v", err)
	}
}

func GetAndValidateCardNumber(t *testing.T, client *basistheoryclient.Client, tokenId string, createCardNumber string) {
	token, err := client.Tokens.Get(
		context.TODO(),
		tokenId,
	)
	FailIfError(t, "Failed to get token", err)
	data, ok := token.Data.(map[string]interface{})
	number, ok := data["number"].(string)
	if !ok {
		t.Fatalf("Data does not contain card number: %v", err)
	}
	if number != createCardNumber {
		t.Fatalf("Failed to create token: %v", err)
	}
}

func CreateApplication(t *testing.T, manageClient *basistheoryclient.Client) string {
	x, err := manageClient.Applications.Create(
		context.TODO(),
		&basistheory.CreateApplicationRequest{
			Name:        "(Deletable) Go-SDK-" + uuid.NewString(),
			Type:        "private",
			Permissions: []string{"token:use"},
		},
	)
	FailIfError(t, "Failed to create application", err)
	applicationId := *x.ID
	t.Cleanup(func() {
		CleanupApplication(t, manageClient, applicationId)
	})
	return applicationId
}

func DeleteApplication(t *testing.T, manageClient *basistheoryclient.Client, applicationId string) {
	e := manageClient.Applications.Delete(
		context.TODO(),
		applicationId,
	)
	FailIfError(t, "Failed to delete application", e)
}

// CleanupApplication deletes an application without failing the test, so that a
// teardown failure neither masks the original failure nor leaves the resource orphaned.
func CleanupApplication(t *testing.T, manageClient *basistheoryclient.Client, applicationId string) {
	if err := manageClient.Applications.Delete(context.TODO(), applicationId); err != nil {
		t.Logf("Failed to clean up application %s: %v", applicationId, err)
	}
}

func DeleteProxy(t *testing.T, manageClient *basistheoryclient.Client, proxyId string) {
	err := manageClient.Proxies.Delete(
		context.TODO(),
		proxyId,
	)
	FailIfError(t, "Failed to delete proxy", err)
}

// CleanupProxy deletes a proxy without failing the test, so that a teardown
// failure neither masks the original failure nor leaves the resource orphaned.
func CleanupProxy(t *testing.T, manageClient *basistheoryclient.Client, proxyId string) {
	if err := manageClient.Proxies.Delete(context.TODO(), proxyId); err != nil {
		t.Logf("Failed to clean up proxy %s: %v", proxyId, err)
	}
}

func CreateReactor(t *testing.T, manageClient *basistheoryclient.Client, applicationId string) string {
	x, err2 := manageClient.Reactors.Create(
		context.TODO(),
		&basistheory.CreateReactorRequest{
			Name: "(Deletable) Go-SDK-" + uuid.NewString(),
			Code: "module.exports = function (req) {return {raw: req.args}}",
			Application: &basistheory.Application{
				ID: StringPtr(applicationId),
			},
			Configuration: nil,
		})
	FailIfError(t, "Failed to create reactor", err2)
	reactorId := *x.ID
	t.Cleanup(func() {
		CleanupReactor(t, manageClient, reactorId)
	})
	return reactorId
}

func React(t *testing.T, client *basistheoryclient.Client, reactorId string) {
	args := map[string]interface{}{
		"key1": StringPtr("Key1-" + uuid.New().String()),
		"key2": StringPtr("Key2-" + uuid.New().String()),
	}
	x, err := client.Reactors.React(
		context.TODO(),
		reactorId,
		map[string]interface{}{
			"args": args,
		},
	)
	FailIfError(t, "Failed to react in Reactor", err)
	actual, _ := x.Raw.(map[string]interface{})
	if *args["key1"].(*string) != actual["key1"].(string) {
		t.Fatalf("Invalid reactor response: %v", err)
	}
	if *args["key2"].(*string) != actual["key2"].(string) {
		t.Fatalf("Expected <" + *args["key2"].(*string) + ">; Actual <" + actual["key1"].(string) + ">")
	}
}

func DeleteReactor(t *testing.T, manageClient *basistheoryclient.Client, reactorId string) {
	e := manageClient.Reactors.Delete(
		context.TODO(),
		reactorId,
	)
	FailIfError(t, "Failed to delete reactor", e)
}

// CleanupReactor deletes a reactor without failing the test, so that a teardown
// failure neither masks the original failure nor leaves the resource orphaned.
func CleanupReactor(t *testing.T, manageClient *basistheoryclient.Client, reactorId string) {
	if err := manageClient.Reactors.Delete(context.TODO(), reactorId); err != nil {
		t.Logf("Failed to clean up reactor %s: %v", reactorId, err)
	}
}

func CreateWebhook(t *testing.T, client *basistheoryclient.Client, url string) string {
	response, err := client.Webhooks.Create(
		context.TODO(),
		&basistheory.CreateWebhookRequest{
			Name:   "(Deletable) Webhook - " + uuid.NewString(),
			URL:    url,
			Events: []string{"token.created"},
		})
	FailIfError(t, "Could not create webhook", err)
	webhookId := response.ID
	t.Cleanup(func() {
		CleanupWebhook(t, client, webhookId)
	})
	return webhookId
}

func UpdateWebhook(t *testing.T, client *basistheoryclient.Client, webhookId string, updateUrl string) {
	_, err := client.Webhooks.Update(
		context.TODO(),
		webhookId,
		&basistheory.UpdateWebhookRequest{
			Name:   "(Deletable) Updated -" + uuid.NewString(),
			URL:    updateUrl,
			Events: []string{"token.created", "token.updated"},
		})
	FailIfError(t, "Unable to update Webhook", err)
}

func DeleteWebhook(t *testing.T, client *basistheoryclient.Client, webhookId string) {
	err := client.Webhooks.Delete(
		context.TODO(),
		webhookId)
	FailIfError(t, "Unable to delete webhook", err)
}

// CleanupWebhook deletes a webhook without failing the test, so that a teardown
// failure neither masks the original failure nor leaves the resource orphaned.
func CleanupWebhook(t *testing.T, client *basistheoryclient.Client, webhookId string) {
	if err := client.Webhooks.Delete(context.TODO(), webhookId); err != nil {
		t.Logf("Failed to clean up webhook %s: %v", webhookId, err)
	}
}

func GetWebhookAssertUrl(t *testing.T, client *basistheoryclient.Client, webhookId string, url string) {
	response, err := client.Webhooks.Get(
		context.TODO(),
		webhookId)
	FailIfError(t, "Unable to get webhook", err)
	if url != response.URL {
		t.Errorf("Expected webhook URL to be %s. Got %s", url, response.URL)
	}
}

func FailIfError(t *testing.T, message string, err error) {
	if err != nil {
		t.Fatalf(message+": %v", err)
	}
}

func CleanupTokenIntent(t *testing.T, client *basistheoryclient.Client, tokenIntentId string) {
	if err := client.TokenIntents.Delete(context.TODO(), tokenIntentId); err != nil {
		t.Logf("Failed to clean up token intent %s: %v", tokenIntentId, err)
	}
}

func CleanupDocument(t *testing.T, client *basistheoryclient.Client, documentId string) {
	err := client.Documents.Delete(context.TODO(), documentId)
	var notFoundError *basistheory.NotFoundError
	if err != nil && !errors.As(err, &notFoundError) {
		t.Logf("Failed to clean up document %s: %v", documentId, err)
	}
}

func AssertUUID(t *testing.T, label string, value string) bool {
	t.Helper()
	if _, err := uuid.Parse(value); err != nil {
		t.Errorf("Expected %s to be a UUID. Got %q", label, value)
		return false
	}
	return true
}

// AssertTokenized accepts either shape a tokenize response uses for a created
// token: the bare token id, or a token object carrying it under "id".
func AssertTokenized(t *testing.T, client *basistheoryclient.Client, label string, value interface{}) {
	t.Helper()
	var tokenId string
	switch v := value.(type) {
	case string:
		tokenId = v
	case map[string]interface{}:
		id, ok := v["id"].(string)
		if !ok {
			t.Errorf("Expected %s to have a string id. Got %v", label, v["id"])
			return
		}
		tokenId = id
	default:
		t.Errorf("Expected %s to be a token id or a token object. Got %T", label, value)
		return
	}
	if !AssertUUID(t, label, tokenId) {
		return
	}
	t.Cleanup(func() {
		CleanupToken(t, client, tokenId)
	})
}

func AsMap(t *testing.T, label string, value interface{}) map[string]interface{} {
	t.Helper()
	actual, ok := value.(map[string]interface{})
	if !ok {
		t.Fatalf("Expected %s to be a JSON object. Got %T", label, value)
	}
	return actual
}

func AsSlice(t *testing.T, label string, value interface{}, minLength int) []interface{} {
	t.Helper()
	actual, ok := value.([]interface{})
	if !ok {
		t.Fatalf("Expected %s to be a JSON array. Got %T", label, value)
	}
	if len(actual) < minLength {
		t.Fatalf("Expected %s to have at least %d items. Got %d", label, minLength, len(actual))
	}
	return actual
}

func DerefString(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func StringPtr(s string) *string {
	return &s
}

func BoolPtr(b bool) *bool {
	return &b
}

func IntPtr(i int) *int {
	return &i
}
