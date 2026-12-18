package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Default listing select query
const listingSelect = `SELECT l.id, l.title, l.material, l.category, l.finish, l.origin,
	       l.block_number, l.book_matched, l.dimensions, l.slabs, l.price, l.price_unit,
	       l.currency, l.negotiable, l.location, l.description, l.images, l.documents,
	       u.id, u.name, u.company, COALESCE(u.city, ''), COALESCE(u.country, ''), u.verified,
	       l.status, l.featured, l.created_at, l.updated_at
	FROM listings l JOIN users u ON u.id = l.seller_id`

type listingRow interface {
	Scan(dest ...any) error
}

func scanListing(row listingRow) (listing, error) {
	var item listing
	var dimensionsJSON, locationJSON, imagesJSON, documentsJSON []byte
	var sellerCity, sellerCountry string
	err := row.Scan(
		&item.ID,
		&item.Title,
		&item.Material,
		&item.Category,
		&item.Finish,
		&item.Origin,
		&item.BlockNumber,
		&item.BookMatched,
		&dimensionsJSON,
		&item.Slabs,
		&item.Price,
		&item.PriceUnit,
		&item.Currency,
		&item.Negotiable,
		&locationJSON,
		&item.Description,
		&imagesJSON,
		&documentsJSON,
		&item.Seller.ID,
		&item.Seller.Name,
		&item.Seller.Company,
		&sellerCity,
		&sellerCountry,
		&item.Seller.Verified,
		&item.Status,
		&item.Featured,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return listing{}, err
	}
	if err := json.Unmarshal(dimensionsJSON, &item.Dimensions); err != nil {
		return listing{}, err
	}
	if err := json.Unmarshal(locationJSON, &item.Location); err != nil {
		return listing{}, err
	}
	if err := json.Unmarshal(imagesJSON, &item.Images); err != nil {
		return listing{}, err
	}
	if len(documentsJSON) > 0 {
		if err := json.Unmarshal(documentsJSON, &item.Documents); err != nil {
			return listing{}, err
		}
	}
	if item.Images == nil {
		item.Images = []string{}
	}
	item.Seller.Location = geoLocation{City: sellerCity, Country: sellerCountry}
	return item, nil
}

// Split a comma-separated query parameter into a list of trimmed strings
func splitQueryList(value string) []string {
	var result []string
	for _, part := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// Parse a query parameter as a non-negative float
func parseQueryFloat(r *http.Request, key string) (*float64, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || parsed < 0 || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return nil, fmt.Errorf("%s must be a non-negative number", key)
	}
	return &parsed, nil
}

// List listings endpoint with optional filters and pagination
func (api *API) listListings(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	sellerID := strings.TrimSpace(query.Get("sellerId"))
	if sellerID != "" {
		account, ok := api.authenticate(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "A valid bearer token is required.")
			return
		}
		if account.ID != sellerID && account.Role != "admin" {
			writeError(w, http.StatusForbidden, "forbidden", "You can only view your own listings.")
			return
		}
	}

	page, err := strconv.Atoi(query.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	pageSize, err := strconv.Atoi(query.Get("pageSize"))
	if err != nil || pageSize < 1 {
		pageSize = 12
	}
	if pageSize > 50 {
		pageSize = 50
	}

	where := []string{}
	args := []any{}
	add := func(condition string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(condition, len(args)))
	}
	if sellerID == "" {
		where = append(where, "l.status = 'active'")
	} else {
		add("l.seller_id = $%d", sellerID)
		if statuses := splitQueryList(query.Get("status")); len(statuses) > 0 {
			add("l.status = ANY($%d::text[])", statuses)
		}
	}
	if categories := splitQueryList(query.Get("category")); len(categories) > 0 {
		for _, category := range categories {
			if !validateEnum(category, "marble", "granite", "quartzite", "travertine", "onyx", "limestone", "slate", "engineered") {
				writeError(w, http.StatusBadRequest, "invalid_filter", "Unknown material category.")
				return
			}
		}
		add("l.category = ANY($%d::text[])", categories)
	}
	if finishes := splitQueryList(query.Get("finish")); len(finishes) > 0 {
		for _, finish := range finishes {
			if !validateEnum(finish, "polished", "honed", "brushed", "leathered", "flamed", "sawn") {
				writeError(w, http.StatusBadRequest, "invalid_filter", "Unknown surface finish.")
				return
			}
		}
		add("l.finish = ANY($%d::text[])", finishes)
	}
	if country := strings.ToUpper(strings.TrimSpace(query.Get("country"))); country != "" {
		add("jsonb_extract_path_text(l.location, 'country') = $%d", country)
	}
	if q := strings.TrimSpace(query.Get("q")); q != "" {
		args = append(args, "%"+strings.ReplaceAll(q, "%", "\\%")+"%")
		position := len(args)
		where = append(where, fmt.Sprintf(
			"(l.title ILIKE $%d OR l.material ILIKE $%d OR COALESCE(l.origin, '') ILIKE $%d OR COALESCE(jsonb_extract_path_text(l.location, 'city'), '') ILIKE $%d OR u.name ILIKE $%d OR COALESCE(u.company, '') ILIKE $%d)",
			position, position, position, position, position, position,
		))
	}
	minPrice, err := parseQueryFloat(r, "minPrice")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	if minPrice != nil {
		add("l.price >= $%d", *minPrice)
	}
	maxPrice, err := parseQueryFloat(r, "maxPrice")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	if maxPrice != nil {
		add("l.price <= $%d", *maxPrice)
	}
	minSlabs, err := parseQueryFloat(r, "minSlabs")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	if minSlabs != nil {
		add("l.slabs >= $%d", *minSlabs)
	}
	minThickness, err := parseQueryFloat(r, "minThickness")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	if minThickness != nil {
		add("(l.dimensions->>'thickness')::numeric >= $%d", *minThickness)
	}
	maxThickness, err := parseQueryFloat(r, "maxThickness")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	if maxThickness != nil {
		add("(l.dimensions->>'thickness')::numeric <= $%d", *maxThickness)
	}

	whereSQL := strings.Join(where, " AND ")
	countSQL := "SELECT COUNT(*) FROM listings l JOIN users u ON u.id=l.seller_id WHERE " + whereSQL
	var total int
	if err := api.db.QueryRow(r.Context(), countSQL, args...).Scan(&total); err != nil {
		api.logger.Error("count listings", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to search listings.")
		return
	}

	orderBy := "l.created_at DESC"
	switch query.Get("sort") {
	case "price_asc":
		orderBy = "l.price ASC, l.created_at DESC"
	case "price_desc":
		orderBy = "l.price DESC, l.created_at DESC"
	case "area_desc":
		orderBy = "((l.dimensions->>'width')::numeric * (l.dimensions->>'height')::numeric * l.slabs) DESC"
	case "", "recent":
	default:
		writeError(w, http.StatusBadRequest, "invalid_sort", "Unknown listing sort order.")
		return
	}

	listArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	listSQL := listingSelect + " WHERE " + whereSQL + " ORDER BY " + orderBy +
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(listArgs)-1, len(listArgs))
	rows, err := api.db.Query(r.Context(), listSQL, listArgs...)
	if err != nil {
		api.logger.Error("search listings", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to search listings.")
		return
	}
	defer rows.Close()
	items := make([]listing, 0)
	for rows.Next() {
		item, err := scanListing(rows)
		if err != nil {
			api.logger.Error("decode listing", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read listings.")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read listings.")
		return
	}
	writeJSON(w, http.StatusOK, listingPage{Items: items, Total: total, Page: page, PageSize: pageSize})
}

// Featured listings endpoint with optional limit parameter
func (api *API) featuredListings(w http.ResponseWriter, r *http.Request) {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 {
		limit = 6
	}
	if limit > 12 {
		limit = 12
	}
	rows, err := api.db.Query(r.Context(), listingSelect+" WHERE l.status='active' AND l.featured=true ORDER BY l.created_at DESC LIMIT $1", limit)
	if err != nil {
		api.logger.Error("load featured listings", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to load featured listings.")
		return
	}
	defer rows.Close()
	items := make([]listing, 0)
	for rows.Next() {
		item, err := scanListing(rows)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read listings.")
			return
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, items)
}

// Get listing by ID endpoint
func (api *API) getListing(w http.ResponseWriter, r *http.Request) {
	item, err := scanListing(api.db.QueryRow(r.Context(), listingSelect+" WHERE l.id=$1", r.PathValue("id")))
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "listing_not_found", "Listing not found.")
		return
	}
	if err != nil {
		api.logger.Error("load listing", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to load listing.")
		return
	}
	if item.Status != "active" {
		account, ok := api.authenticate(r)
		if !ok {
			writeError(w, http.StatusNotFound, "listing_not_found", "Listing not found.")
			return
		}
		if account.ID != item.Seller.ID && account.Role != "admin" {
			writeError(w, http.StatusNotFound, "listing_not_found", "Listing not found.")
			return
		}
	}
	writeJSON(w, http.StatusOK, item)
}

// Create listing request payload
type createListingPayload struct {
	Title       string      `json:"title"`
	Material    string      `json:"material"`
	Category    string      `json:"category"`
	Finish      string      `json:"finish"`
	Origin      *string     `json:"origin"`
	BlockNumber *string     `json:"blockNumber"`
	BookMatched bool        `json:"bookMatched"`
	Dimensions  dimensions  `json:"dimensions"`
	Slabs       int         `json:"slabs"`
	Price       float64     `json:"price"`
	PriceUnit   string      `json:"priceUnit"`
	Currency    string      `json:"currency"`
	Negotiable  bool        `json:"negotiable"`
	Location    geoLocation `json:"location"`
	Description *string     `json:"description"`
	Images      []string    `json:"images"`
}

func (api *API) createListing(w http.ResponseWriter, r *http.Request) {
	var payload createListingPayload
	if err := decodeJSON(w, r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON.")
		return
	}
	payload.Title = cleanText(payload.Title, 180)
	payload.Material = cleanText(payload.Material, 100)
	payload.Currency = strings.ToUpper(strings.TrimSpace(payload.Currency))
	if payload.Currency == "" {
		payload.Currency = "EUR"
	}
	payload.Location.City = cleanText(payload.Location.City, 100)
	payload.Location.Country = strings.ToUpper(cleanText(payload.Location.Country, 2))
	if len(payload.Title) < 5 || len(payload.Material) < 2 ||
		!validateEnum(payload.Category, "marble", "granite", "quartzite", "travertine", "onyx", "limestone", "slate", "engineered") ||
		!validateEnum(payload.Finish, "polished", "honed", "brushed", "leathered", "flamed", "sawn") ||
		!validateEnum(payload.PriceUnit, "sqm", "slab") || payload.Dimensions.Width <= 0 ||
		payload.Dimensions.Height <= 0 || payload.Dimensions.Thickness <= 0 || payload.Slabs <= 0 ||
		payload.Price <= 0 || len(payload.Currency) != 3 || payload.Location.City == "" ||
		payload.Location.Country == "" || len(payload.Images) == 0 || len(payload.Images) > 8 {
		writeError(w, http.StatusBadRequest, "validation_failed", "Listing details are incomplete or invalid.")
		return
	}
	for _, imageURL := range payload.Images {
		if !strings.HasPrefix(imageURL, "/uploads/") && !strings.HasPrefix(imageURL, "https://") {
			writeError(w, http.StatusBadRequest, "invalid_image", "Listing images must be uploaded first.")
			return
		}
	}

	account := authenticatedUser(r)
	id, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to create listing.")
		return
	}
	dimensionsJSON, _ := json.Marshal(payload.Dimensions)
	locationJSON, _ := json.Marshal(payload.Location)
	imagesJSON, _ := json.Marshal(payload.Images)
	var itemID string
	err = api.db.QueryRow(r.Context(), `
		INSERT INTO listings (id, seller_id, title, material, category, finish, origin,
		  block_number, book_matched, dimensions, slabs, price, price_unit, currency,
		  negotiable, location, description, images)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		RETURNING id`,
		id, account.ID, payload.Title, payload.Material, payload.Category, payload.Finish,
		payload.Origin, payload.BlockNumber, payload.BookMatched, dimensionsJSON, payload.Slabs,
		payload.Price, payload.PriceUnit, payload.Currency, payload.Negotiable, locationJSON,
		payload.Description, imagesJSON,
	).Scan(&itemID)
	if err != nil {
		api.logger.Error("create listing", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to publish listing.")
		return
	}
	item, err := scanListing(api.db.QueryRow(r.Context(), listingSelect+" WHERE l.id=$1", itemID))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to load published listing.")
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

// Archive listing endpoint
func (api *API) archiveListing(w http.ResponseWriter, r *http.Request) {
	account := authenticatedUser(r)
	var sellerID string
	err := api.db.QueryRow(r.Context(), "SELECT seller_id FROM listings WHERE id=$1", r.PathValue("id")).Scan(&sellerID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "listing_not_found", "Listing not found.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to archive listing.")
		return
	}
	if account.ID != sellerID && account.Role != "admin" {
		writeError(w, http.StatusForbidden, "forbidden", "You can only archive your own listings.")
		return
	}
	_, err = api.db.Exec(r.Context(), "UPDATE listings SET status='archived', updated_at=NOW() WHERE id=$1", r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to archive listing.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
