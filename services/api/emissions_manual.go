package main

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Permet d'enregistrer une émission déjà calculée côté frontend (ou via un autre service),
// en conservant la traçabilité du facteur utilisé.
// Objectif: découpler le calcul "physique" (kWh, km, litres, tkm...) du vieux proxy spend-based.

type ManualEmissionsHandler struct {
	db *pgxpool.Pool
}

func NewManualEmissionsHandler(db *pgxpool.Pool) *ManualEmissionsHandler {
	return &ManualEmissionsHandler{db: db}
}

type attachEmissionRequest struct {
	Scope             string  `json:"scope" binding:"required"` // "1","2","3"
	TCO2e             float64 `json:"tco2e" binding:"required"` // tonnes CO2e
	Methodology       string  `json:"methodology_version"`      // ex: "carbon-modules-v1"
	FactorName        string  `json:"factor_name"`
	FactorUnit        string  `json:"factor_unit"`
	FactorValue       float64 `json:"factor_value"`
	FactorSource      string  `json:"factor_source"`
	FactorVersion     string  `json:"factor_version"`
	GWP               string  `json:"gwp"`
	EstimationDetails string  `json:"estimation_details"` // libre, audit (optionnel)
}

// POST /api/tenants/:tenantId/entries/:entryId/emissions
func (h *ManualEmissionsHandler) AttachEmissionToEntry(c *gin.Context) {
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
	entryID, err := strconv.ParseInt(entryIDStr, 10, 64)
	if err != nil || entryID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "entryId invalide"})
		return
	}

	var req attachEmissionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "payload invalide", "details": err.Error()})
		return
	}
	if req.Scope != "1" && req.Scope != "2" && req.Scope != "3" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope invalide (attendu: 1,2,3)"})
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

	// Vérifie que l'entrée appartient au tenant.
	var exists int
	err = h.db.QueryRow(ctx, `SELECT 1 FROM entries WHERE id = $1 AND tenant_id = $2`, entryID, tenantIDInt).Scan(&exists)
	if err != nil {
		if err == pgx.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "entrée non trouvée"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "erreur interne"})
		return
	}

	// Insert d'une emission calculée (trace factor_*)
	methodology := req.Methodology
	if methodology == "" {
		methodology = "carbon-modules-v1"
	}
	if req.GWP == "" {
		req.GWP = "AR6"
	}
	if req.FactorVersion == "" {
		req.FactorVersion = "v1"
	}

	var emissionID int64
	err = h.db.QueryRow(ctx,
		`INSERT INTO emissions (
			entry_id, tenant_id, scope, tco2e, methodology_version,
			factor_name, factor_unit, factor_value, factor_source, factor_version, gwp
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		RETURNING id`,
		entryID,
		tenantIDInt,
		req.Scope,
		req.TCO2e,
		methodology,
		nullIfEmpty(req.FactorName),
		nullIfEmpty(req.FactorUnit),
		req.FactorValue,
		nullIfEmpty(req.FactorSource),
		nullIfEmpty(req.FactorVersion),
		nullIfEmpty(req.GWP),
	).Scan(&emissionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "impossible d'enregistrer l'émission", "details": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"emission_id": emissionID,
		"entry_id":    entryID,
		"scope":       req.Scope,
		"tco2e":       req.TCO2e,
	})
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}




