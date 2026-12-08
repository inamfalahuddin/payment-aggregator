package docs_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"payment-aggregator/internal/docs"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"
)

func TestSwaggerEndpoints(t *testing.T) {
	app := fiber.New()
	app.Get("/docs", docs.SwaggerUIHandler())
	app.Get("/docs/openapi.yaml", docs.OpenAPISpecHandler())

	// 1. Swagger UI HTML
	reqUI := httptest.NewRequest(http.MethodGet, "/docs", nil)
	respUI, err := app.Test(reqUI, -1)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, respUI.StatusCode)
	bodyUI, err := io.ReadAll(respUI.Body)
	require.NoError(t, err)
	require.Contains(t, string(bodyUI), "/docs/openapi.yaml")
	require.Contains(t, string(bodyUI), "SwaggerUIBundle")

	// 2. OpenAPI YAML Spec
	reqSpec := httptest.NewRequest(http.MethodGet, "/docs/openapi.yaml", nil)
	respSpec, err := app.Test(reqSpec, -1)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, respSpec.StatusCode)
	bodySpec, err := io.ReadAll(respSpec.Body)
	require.NoError(t, err)
	specStr := string(bodySpec)
	require.Contains(t, specStr, "openapi: 3.0.3")
	require.Contains(t, specStr, "/v1/payments:")
	require.Contains(t, specStr, "/v1/{vendor}/circuit:")
}
