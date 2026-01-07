package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CarbonHandler regroupe les endpoints liés au calcul et à la synthèse carbone.
type CarbonHandler struct {
	db *pgxpool.Pool
}

func NewCarbonHandler(db *pgxpool.Pool) *CarbonHandler {
	return &CarbonHandler{db: db}
}

// Facteur d'émission étendu (MVP amélioré)
type factorDef struct {
	Name        string
	Value       float64 // valeur numérique (kgCO2e / unité)
	Unit        string  // ex: kgCO2e/EUR, kgCO2e/L
	Scope       string  // "1","2","3"
	Source      string  // référence courte (ADEME, BEIS, DEFRA…)
	Version     string  // version du facteur
	GWP         string  // AR6 par défaut
	Methodology string  // nom interne de la méthodo
}

func pickFactor(category, entryType string) factorDef {
	key := strings.ToLower(strings.TrimSpace(category))
	t := strings.ToLower(strings.TrimSpace(entryType))

	// Petite bibliothèque statique pour le MVP renforcé.
	// Valeurs simplifiées mais avec scopes explicites.
	electricityEU := factorDef{
		Name:        "electricity_eu_avg",
		Value:       0.15, // kgCO2e/EUR (proxy EU mix)
		Unit:        "kgCO2e/EUR",
		Scope:       "2",
		Source:      "EU mix (proxy)",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}
	electricityFR := factorDef{
		Name:        "electricity_france",
		Value:       0.06, // kgCO2e/EUR (proxy FR faible intensité)
		Unit:        "kgCO2e/EUR",
		Scope:       "2",
		Source:      "FR mix (proxy)",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}
	electricityUS := factorDef{
		Name:        "electricity_us",
		Value:       0.35, // kgCO2e/EUR (proxy US plus carboné)
		Unit:        "kgCO2e/EUR",
		Scope:       "2",
		Source:      "US mix (proxy)",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	fuel := factorDef{
		Name:        "diesel_petrol_avg",
		Value:       2.31, // kgCO2e / L
		Unit:        "kgCO2e/L",
		Scope:       "1",
		Source:      "ADEME proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	naturalGas := factorDef{
		Name:        "natural_gas_avg",
		Value:       0.20, // kgCO2e/EUR proxy
		Unit:        "kgCO2e/EUR",
		Scope:       "1",
		Source:      "Proxy gaz",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	refrigerant := factorDef{
		Name:        "refrigerants_r410a_proxy",
		Value:       0.40, // kgCO2e/EUR proxy (faute de kg produit)
		Unit:        "kgCO2e/EUR",
		Scope:       "1",
		Source:      "Proxy HFC",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	flight := factorDef{
		Name:        "flight_avg",
		Value:       0.6, // kgCO2e / EUR
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "ICAO proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	train := factorDef{
		Name:        "train_avg",
		Value:       0.1,
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "Rail proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	freight := factorDef{
		Name:        "freight_avg",
		Value:       0.45, // kgCO2e/EUR transport marchandises
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "Freight proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	cloud := factorDef{
		Name:        "cloud_avg",
		Value:       0.05, // kgCO2e/EUR pour usages cloud
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "Cloud proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	purchases := factorDef{
		Name:        "purchases_avg",
		Value:       0.3, // kgCO2e/EUR achats généraux
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "Spend proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	waste := factorDef{
		Name:        "waste_avg",
		Value:       0.2,
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "Waste proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	generic := factorDef{
		Name:        "generic_spend",
		Value:       0.25,
		Unit:        "kgCO2e/EUR",
		Scope:       "3",
		Source:      "Proxy",
		Version:     "v1.0",
		GWP:         "AR6",
		Methodology: "mvp-factors-v1",
	}

	switch {
	case strings.Contains(key, "avion") || strings.Contains(t, "flight"):
		return flight
	case strings.Contains(key, "train"):
		return train
	case strings.Contains(key, "élec") || strings.Contains(key, "electric") || strings.Contains(t, "energy"):
		// localisation simplifiée
		if strings.Contains(key, "fr") || strings.Contains(key, "france") {
			return electricityFR
		}
		if strings.Contains(key, "us") || strings.Contains(key, "usa") {
			return electricityUS
		}
		return electricityEU
	case strings.Contains(key, "fuel") || strings.Contains(key, "carburant") || strings.Contains(key, "essence") ||
		strings.Contains(key, "diesel") || strings.Contains(t, "fuel"):
		return fuel
	case strings.Contains(key, "gaz") || strings.Contains(t, "gas"):
		return naturalGas
	case strings.Contains(key, "froid") || strings.Contains(key, "frigo") || strings.Contains(key, "hfc") || strings.Contains(key, "r410") || strings.Contains(key, "refrigerant"):
		return refrigerant
	case strings.Contains(key, "cloud") || strings.Contains(t, "cloud") || strings.Contains(key, "saas"):
		return cloud
	case strings.Contains(key, "transport") || strings.Contains(key, "freight") || strings.Contains(key, "shipping"):
		return freight
	case strings.Contains(key, "achat") || strings.Contains(key, "purchase") || strings.Contains(key, "compta") || strings.Contains(key, "erp"):
		return purchases
	case strings.Contains(key, "déchet") || strings.Contains(key, "waste"):
		return waste
	default:
		return generic
	}
}

type computeEmissionResponse struct {
	EntryID           int64   `json:"entry_id"`
	EmissionID        int64   `json:"emission_id"`
	Scope             string  `json:"scope"`
	TCO2e             float64 `json:"tco2e"`
	FactorName        string  `json:"factor_name"`
	FactorUnit        string  `json:"factor_unit"`
	FactorValue       float64 `json:"factor_value"`
	FactorSource      string  `json:"factor_source"`
	FactorVersion     string  `json:"factor_version"`
	GWP               string  `json:"gwp"`
	Methodology       string  `json:"methodology"`
	EstimationDetails string  `json:"estimation_details"`
}

// POST /api/tenants/:tenantId/entries/:entryId/compute-emission
// Calcule une émission simple à partir du montant et de la catégorie, et la stocke dans la table emissions.
func (h *CarbonHandler) ComputeEmissionForEntry(c *gin.Context) {
	claimsVal, ok := c.Get("user")
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "non authentifié"})
		return
	}
	claims := claimsVal.(jwt.MapClaims)

	pathTenant := c.Param("tenantId")
	tenantIDFromToken := claims["tenant_id"]
	if pathTenant != toStringID(tenantIDFromToken) {
		c.JSON(http.StatusForbidden, gin.H{"error": "accès interdit à ce tenant"})
		return
	}

	entryIDStr := c.Param("entryId")
	if entryIDStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "entryId manquant"})
		return
	}
	entryID, err := strconv.ParseInt(entryIDStr, 10, 64)
	if err != nil || entryID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "entryId invalide"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	// Convertir tenantIDFromToken en int64
	var tenantIDInt int64
	switch v := tenantIDFromToken.(type) {
	case float64:
		tenantIDInt = int64(v)
	case int64:
		tenantIDInt = v
	case int:
		tenantIDInt = int64(v)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "format tenant_id invalide"})
		return
	}

	// Récupère l'entrée et vérifie qu'elle appartient bien au tenant.
	var e Entry
	row := h.db.QueryRow(ctx,
		`SELECT id, tenant_id, type, amount, currency, date, category, source, created_at
		 FROM entries
		 WHERE id = $1 AND tenant_id = $2`,
		entryID,
		tenantIDInt,
	)

	var category, source *string
	err = row.Scan(
		&e.ID,
		&e.TenantID,
		&e.Type,
		&e.Amount,
		&e.Currency,
		&e.Date,
		&category,
		&source,
		&e.CreatedAt,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "entrée non trouvée"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur lors de la récupération de l'entrée"})
		return
	}

	catVal := ""
	if category != nil {
		catVal = *category
	}
	factor := pickFactor(catVal, e.Type)

	// Conversion en tCO2e.
	amount := e.Amount

	var kg float64
	estimation := ""

	// Cas spécial carburant : valeur en kgCO2e/L -> on convertit l'euro en litres par un prix moyen.
	if factor.Unit == "kgCO2e/L" {
		const avgFuelPricePerLitre = 1.85
		litres := amount / avgFuelPricePerLitre
		if litres < 0 {
			litres = 0
		}
		kg = litres * factor.Value
		estimation = "Montant converti en litres (1.85 €/L) puis facteur 2.31 kgCO2e/L"
	} else {
		// Par défaut : facteur en kgCO2e / EUR.
		kg = amount * factor.Value
		estimation = "Facteur appliqué en kgCO2e/EUR"
	}

	tco2e := kg / 1000.0

	var emissionID int64
	err = h.db.QueryRow(ctx,
		`INSERT INTO emissions (
			entry_id, tenant_id, scope, tco2e, methodology_version,
			factor_name, factor_unit, factor_value, factor_source, factor_version, gwp
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id`,
		e.ID,
		e.TenantID,
		factor.Scope,
		tco2e,
		factor.Methodology,
		factor.Name,
		factor.Unit,
		factor.Value,
		factor.Source,
		factor.Version,
		factor.GWP,
	).Scan(&emissionID)
	if err != nil {
		// Le plus fréquent en dev: schéma DB pas à jour (colonnes factor_* manquantes sur une table déjà existante).
		log.Printf("[CARBON] insert emission failed (tenant=%d entry=%d): %v", e.TenantID, e.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   "impossible d'enregistrer l'émission",
			"details": err.Error(),
			"hint":   "Vérifie que le schéma DB est à jour (ALTER TABLE emissions ADD COLUMN IF NOT EXISTS ...).",
		})
		return
	}

	c.JSON(http.StatusCreated, computeEmissionResponse{
		EntryID:           e.ID,
		EmissionID:        emissionID,
		Scope:             factor.Scope,
		TCO2e:             tco2e,
		FactorName:        factor.Name,
		FactorUnit:        factor.Unit,
		FactorValue:       factor.Value,
		FactorSource:      factor.Source,
		FactorVersion:     factor.Version,
		GWP:               factor.GWP,
		Methodology:       factor.Methodology,
		EstimationDetails: estimation,
	})
}

type emissionsSummaryResponse struct {
	TenantID       string             `json:"tenant_id"`
	TotalTCO2e     float64            `json:"total_tco2e"`
	ByScope        map[string]float64 `json:"by_scope"`
	EntriesCount   int64              `json:"entries_count"`
	EmissionsCount int64              `json:"emissions_count"`
}

// GET /api/tenants/:tenantId/emissions/summary
// Retourne un petit résumé multi-tenant des émissions calculées.
func (h *CarbonHandler) EmissionsSummary(c *gin.Context) {
	claimsVal, ok := c.Get("user")
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "non authentifié"})
		return
	}
	claims := claimsVal.(jwt.MapClaims)

	pathTenant := c.Param("tenantId")
	tenantIDFromToken := claims["tenant_id"]
	if pathTenant != toStringID(tenantIDFromToken) {
		c.JSON(http.StatusForbidden, gin.H{"error": "accès interdit à ce tenant"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	// Convertir tenantIDFromToken en int64
	var tenantIDInt int64
	switch v := tenantIDFromToken.(type) {
	case float64:
		tenantIDInt = int64(v)
	case int64:
		tenantIDInt = v
	case int:
		tenantIDInt = int64(v)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "format tenant_id invalide"})
		return
	}

	// Agrégation par scope.
	rows, err := h.db.Query(ctx,
		`SELECT scope, COALESCE(SUM(tco2e), 0) 
		 FROM emissions 
		 WHERE tenant_id = $1 
		 GROUP BY scope`,
		tenantIDInt,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur lors de la récupération des émissions"})
		return
	}
	defer rows.Close()

	byScope := make(map[string]float64)
	var total float64
	for rows.Next() {
		var scope string
		var sum float64
		if err := rows.Scan(&scope, &sum); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur lors de l'agrégation des émissions"})
			return
		}
		byScope[scope] = sum
		total += sum
	}

	// Stat basique sur le nombre d'entrées et d'émissions.
	var entriesCount, emissionsCount int64
	if err := h.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM entries WHERE tenant_id = $1`,
		tenantIDInt,
	).Scan(&entriesCount); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur lors du comptage des entrées"})
		return
	}

	if err := h.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM emissions WHERE tenant_id = $1`,
		tenantIDInt,
	).Scan(&emissionsCount); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur lors du comptage des émissions"})
		return
	}

	c.JSON(http.StatusOK, emissionsSummaryResponse{
		TenantID:       pathTenant,
		TotalTCO2e:     total,
		ByScope:        byScope,
		EntriesCount:   entriesCount,
		EmissionsCount: emissionsCount,
	})
}

// GET /api/tenants/:tenantId/emissions
func (h *CarbonHandler) ListEmissions(c *gin.Context) {
	claimsVal, ok := c.Get("user")
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "non authentifié"})
		return
	}
	claims := claimsVal.(jwt.MapClaims)

	pathTenant := c.Param("tenantId")
	tenantIDFromToken := claims["tenant_id"]
	if pathTenant != toStringID(tenantIDFromToken) {
		c.JSON(http.StatusForbidden, gin.H{"error": "accès interdit à ce tenant"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	// Convertir tenantIDFromToken en int64
	var tenantIDInt int64
	switch v := tenantIDFromToken.(type) {
	case float64:
		tenantIDInt = int64(v)
	case int64:
		tenantIDInt = v
	case int:
		tenantIDInt = int64(v)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "format tenant_id invalide"})
		return
	}

	rows, err := h.db.Query(ctx,
		`SELECT id, entry_id, scope, tco2e, computed_at
		 FROM emissions
		 WHERE tenant_id = $1
		 ORDER BY computed_at DESC
		 LIMIT 100`,
		tenantIDInt,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur lors de la récupération des émissions"})
		return
	}
	defer rows.Close()

	// IMPORTANT: un slice nil est sérialisé en `null` en JSON.
	// Pour le frontend, on préfère toujours `[]`.
	emissions := make([]map[string]interface{}, 0)
	for rows.Next() {
		var id, entryID int64
		var scope string
		var tco2e float64
		var computedAt time.Time
		err := rows.Scan(&id, &entryID, &scope, &tco2e, &computedAt)
		if err != nil {
			continue
		}
		emissions = append(emissions, map[string]interface{}{
			"id":          id,
			"entry_id":    entryID,
			"scope":       scope,
			"tco2e":       tco2e,
			"computed_at": computedAt.Format(time.RFC3339),
		})
	}

	c.JSON(http.StatusOK, emissions)
}
