package main

import (
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// InvoiceAnalysisHandler retourne une analyse IA simplifiée (MVP) d'une facture.
// Objectif: ne pas impacter le calcul manuel existant. On renvoie une estimation légère.
type InvoiceAnalysisHandler struct{}

type invoiceLine struct {
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"`
	Category    string  `json:"category"`
	Scope       string  `json:"scope"`
	FootprintKg float64 `json:"footprint_kg"`
}

type invoiceAnalysisResponse struct {
	Supplier    string        `json:"supplier"`
	InvoiceDate string        `json:"invoice_date"`
	Total       float64       `json:"total"`
	Currency    string        `json:"currency"`
	Lines       []invoiceLine `json:"lines"`
	SummaryKg   float64       `json:"summary_kg"`
	Notes       string        `json:"notes"`
}

func NewInvoiceAnalysisHandler() *InvoiceAnalysisHandler {
	return &InvoiceAnalysisHandler{}
}

// POST /api/tenants/:tenantId/invoices/analyze
func (h *InvoiceAnalysisHandler) Analyze(c *gin.Context) {
	claimsVal, ok := c.Get("user")
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "non authentifié"})
		return
	}
	claims := claimsVal.(jwt.MapClaims)
	tenantFromPath := c.Param("tenantId")
	if tenantFromPath != toStringID(claims["tenant_id"]) {
		c.JSON(http.StatusForbidden, gin.H{"error": "accès interdit à ce tenant"})
		return
	}

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "fichier manquant", "details": err.Error()})
		return
	}
	defer file.Close()

	contentType := header.Header.Get("Content-Type")
	if contentType == "" {
		buf := make([]byte, 512)
		n, _ := file.Read(buf)
		contentType = http.DetectContentType(buf[:n])
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			// best effort
		}
	}
	if !isAllowedMime(contentType) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "type de fichier non supporté", "details": contentType})
		return
	}

	// Lecture du contenu (MVP sans OCR) : on ne stocke pas, on se contente de lire quelques octets
	raw, _ := io.ReadAll(file)
	_ = raw

	resp, _ := quickExtract(header)
	c.JSON(http.StatusOK, resp)
}

func quickExtract(header *multipart.FileHeader) (invoiceAnalysisResponse, error) {
	name := strings.ToLower(header.Filename)
	supplier := strings.TrimSuffix(filepath.Base(header.Filename), filepath.Ext(header.Filename))
	if supplier == "" {
		supplier = "Fournisseur"
	}

	// Heuristique simple : si le nom contient elec, gaz, fuel, on applique des facteurs.
	lines := []invoiceLine{}
	total := 0.0
	currency := "EUR"

	if strings.Contains(name, "elec") || strings.Contains(name, "edf") || strings.Contains(name, "electric") {
		// Suppose 1 000 kWh
		kwh := 1000.0
		ef := 0.053 // kgCO2e/kWh France
		kg := kwh * ef
		lines = append(lines, invoiceLine{
			Description: "Électricité (estimation 1 000 kWh)",
			Amount:      0,
			Currency:    currency,
			Category:    "Énergie - Électricité",
			Scope:       "Scope 2",
			FootprintKg: kg,
		})
		total = 0
	} else if strings.Contains(name, "gaz") || strings.Contains(name, "gas") {
		vol := 1200.0 // kWh PCS estimés
		ef := 0.204
		kg := vol * ef
		lines = append(lines, invoiceLine{
			Description: "Gaz naturel (estimation 1200 kWh)",
			Amount:      0,
			Currency:    currency,
			Category:    "Énergie - Gaz",
			Scope:       "Scope 1",
			FootprintKg: kg,
		})
		total = 0
	} else {
		// fallback : achat générique
		total = 500.0
		intensity := 0.4 // kgCO2e/€
		kg := total * intensity
		lines = append(lines, invoiceLine{
			Description: "Achat (intensité moyenne 0,4 kg/€)",
			Amount:      total,
			Currency:    currency,
			Category:    "Achats génériques",
			Scope:       "Scope 3",
			FootprintKg: kg,
		})
	}

	sumKg := 0.0
	for _, l := range lines {
		sumKg += l.FootprintKg
	}

	return invoiceAnalysisResponse{
		Supplier:    supplier,
		InvoiceDate: time.Now().Format("2006-01-02"),
		Total:       total,
		Currency:    currency,
		Lines:       lines,
		SummaryKg:   sumKg,
		Notes:       "MVP: extraction simple basée sur le nom du fichier. Affinez en éditant côté front.",
	}, nil
}

