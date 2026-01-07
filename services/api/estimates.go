package main

import (
	"math"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// EstimatesHandler expose des petits endpoints publics d'estimation
// (inspirés de Carbon Interface / CarbonLedger) sans persister en base.
type EstimatesHandler struct{}

func NewEstimatesHandler() *EstimatesHandler {
	return &EstimatesHandler{}
}

// --- Shipping ---------------------------------------------------------------

type shippingEstimateRequest struct {
	Mode        string  `json:"mode" binding:"required"`         // "road", "sea", "air"
	MassKg      float64 `json:"mass_kg" binding:"required"`      // masse transportée en kg
	DistanceKm  float64 `json:"distance_km" binding:"required"`  // distance parcourue en km
	Origin      string  `json:"origin"`                          // optionnel, métadonnée
	Destination string  `json:"destination"`                     // optionnel, métadonnée
}

type shippingEstimateResponse struct {
	KgCO2e             float64 `json:"kg_co2e"`
	TCO2e              float64 `json:"tco2e"`
	FactorKgPerTonneKm float64 `json:"factor_kg_per_tonne_km"`
	Scope              string  `json:"scope"`       // en général scope 3
	Methodology        string  `json:"methodology"` // identifiant simple de méthodo
}

// POST /api/estimates/shipping
// Estime les émissions d'un transport de marchandises en fonction de la masse,
// de la distance et du mode (routier, maritime, aérien).
func (h *EstimatesHandler) Shipping(c *gin.Context) {
	var req shippingEstimateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "payload invalide", "details": err.Error()})
		return
	}
	if req.MassKg <= 0 || req.DistanceKm <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mass_kg et distance_km doivent être strictement positifs"})
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))

	// Facteurs ultra simplifiés en kgCO2e / tonne.km (ordre de grandeur).
	var factorKgPerTkm float64
	switch mode {
	case "road", "truck", "routier":
		factorKgPerTkm = 0.1
	case "sea", "ship", "maritime":
		factorKgPerTkm = 0.01
	case "air", "plane", "avion":
		factorKgPerTkm = 0.6
	default:
		// Fallback : fret routier moyen
		factorKgPerTkm = 0.1
	}

	tonnes := req.MassKg / 1000.0
	if tonnes < 0 {
		tonnes = 0
	}
	tonneKm := tonnes * req.DistanceKm
	kg := tonneKm * factorKgPerTkm
	t := kg / 1000.0

	c.JSON(http.StatusOK, shippingEstimateResponse{
		KgCO2e:             math.Round(kg*1000) / 1000, // léger arrondi
		TCO2e:              math.Round(t*1000) / 1000,
		FactorKgPerTonneKm: factorKgPerTkm,
		Scope:              "3",
		Methodology:        "shipping-simple-v1",
	})
}

// --- Transactions -----------------------------------------------------------

type transactionEstimateRequest struct {
	Description string  `json:"description" binding:"required"`
	Amount      float64 `json:"amount" binding:"required"`
	Currency    string  `json:"currency" binding:"required"`
	Country     string  `json:"country"`
}

type transactionEstimateResponse struct {
	Category         string  `json:"category"`
	Scope            string  `json:"scope"`
	KgCO2e           float64 `json:"kg_co2e"`
	TCO2e            float64 `json:"tco2e"`
	FactorKgPerEUR   float64 `json:"factor_kg_per_eur"`
	Methodology      string  `json:"methodology"`
	NormalizedInput  string  `json:"normalized_input"`
	FactorName       string  `json:"factor_name"`
	FactorUnit       string  `json:"factor_unit"`
	FactorSource     string  `json:"factor_source"`
	FactorVersion    string  `json:"factor_version"`
	GWP              string  `json:"gwp"`
	EstimationDetail string  `json:"estimation_detail"`
}

// classification inspirée de normalizeActivity, adossée aux nouveaux facteurs.
func classifyTransaction(desc string) (label string, factor factorDef) {
	lower := strings.ToLower(desc)

	switch {
	case strings.Contains(lower, "edf") ||
		strings.Contains(lower, "électricité") ||
		strings.Contains(lower, "electricity") ||
		strings.Contains(lower, "energy"):
		label = "Énergie - Électricité"
		factor = pickFactor("électricité", "energy")
	case strings.Contains(lower, "gaz") ||
		strings.Contains(lower, "gdf") ||
		strings.Contains(lower, "gas"):
		label = "Énergie - Gaz naturel"
		factor = pickFactor("énergie - gaz", "energy")
	case strings.Contains(lower, "uber") ||
		strings.Contains(lower, "bolt") ||
		strings.Contains(lower, "taxi") ||
		strings.Contains(lower, "vtc"):
		label = "Transport - VTC / Taxi"
		factor = pickFactor("transport - vtc", "transport")
	case strings.Contains(lower, "sncf") ||
		strings.Contains(lower, "train") ||
		strings.Contains(lower, "tgv"):
		label = "Transport - Train"
		factor = pickFactor("train", "transport")
	case strings.Contains(lower, "air france") ||
		strings.Contains(lower, "easyjet") ||
		strings.Contains(lower, "ryanair") ||
		strings.Contains(lower, "vol") ||
		strings.Contains(lower, "flight"):
		label = "Transport - Avion"
		factor = pickFactor("avion", "flight")
	case strings.Contains(lower, "total") ||
		strings.Contains(lower, "esso") ||
		strings.Contains(lower, "shell") ||
		strings.Contains(lower, "station") ||
		strings.Contains(lower, "carburant") ||
		strings.Contains(lower, "essence") ||
		strings.Contains(lower, "diesel"):
		label = "Transport - Carburant"
		factor = pickFactor("carburant", "fuel")
	case strings.Contains(lower, "aws") ||
		strings.Contains(lower, "gcp") ||
		strings.Contains(lower, "azure") ||
		strings.Contains(lower, "cloud"):
		label = "Numérique - Cloud"
		factor = pickFactor("cloud", "expense")
	default:
		label = "Autre dépense"
		factor = pickFactor("autre", "expense")
	}
	return
}

// POST /api/estimates/transaction
// Estime les émissions climat d'une transaction financière isolée à partir
// de son libellé et de son montant, façon "Carbon Ledger".
func (h *EstimatesHandler) Transaction(c *gin.Context) {
	var req transactionEstimateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "payload invalide", "details": err.Error()})
		return
	}
	if req.Amount == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "amount doit être non nul"})
		return
	}

	category, factor := classifyTransaction(req.Description)

	// Convertir montant en kg selon l'unité du facteur.
	var kg float64
	var detail string
	effectiveKgPerEUR := factor.Value

	if factor.Unit == "kgCO2e/L" {
		// hypothèse de prix moyen pour convertir EUR -> L
		const avgFuelPricePerLitre = 1.85
		litres := req.Amount / avgFuelPricePerLitre
		if litres < 0 {
			litres = 0
		}
		kg = litres * factor.Value
		effectiveKgPerEUR = factor.Value / avgFuelPricePerLitre
		detail = "Montant converti en litres (1.85 €/L) puis facteur kgCO2e/L"
	} else {
		kg = req.Amount * factor.Value
		detail = "Facteur en kgCO2e/EUR appliqué"
	}

	t := kg / 1000.0

	c.JSON(http.StatusOK, transactionEstimateResponse{
		Category:         category,
		Scope:            factor.Scope,
		KgCO2e:           math.Round(kg*1000) / 1000,
		TCO2e:            math.Round(t*1000) / 1000,
		FactorKgPerEUR:   effectiveKgPerEUR,
		Methodology:      "transaction-simple-v1",
		NormalizedInput:  strings.TrimSpace(req.Description),
		FactorName:       factor.Name,
		FactorUnit:       factor.Unit,
		FactorSource:     factor.Source,
		FactorVersion:    factor.Version,
		GWP:              factor.GWP,
		EstimationDetail: detail,
	})
}


