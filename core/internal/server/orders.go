package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Create order request payload
type createOrderPayload struct {
	ListingID       string  `json:"listingId"`
	Quantity        int     `json:"quantity"`
	ShippingAddress *string `json:"shippingAddress"`
	Notes           *string `json:"notes"`
}

func (api *API) createOrder(w http.ResponseWriter, r *http.Request) {
	var payload createOrderPayload
	if err := decodeJSON(w, r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON.")
		return
	}
	payload.ListingID = strings.TrimSpace(payload.ListingID)
	if payload.ListingID == "" || payload.Quantity < 1 || payload.Quantity > 1000 ||
		payload.ShippingAddress == nil || len(strings.TrimSpace(*payload.ShippingAddress)) < 5 {
		writeError(w, http.StatusBadRequest, "validation_failed", "A listing, quantity and shipping address are required.")
		return
	}
	address := cleanText(*payload.ShippingAddress, 500)
	if payload.Notes != nil {
		payload.Notes = optionalText(*payload.Notes, 1000)
	}

	account := authenticatedUser(r)
	tx, err := api.db.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to place order.")
		return
	}
	defer tx.Rollback(r.Context())

	item, err := scanListing(tx.QueryRow(r.Context(), listingSelect+" WHERE l.id=$1 FOR UPDATE OF l", payload.ListingID))
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "listing_not_found", "Listing not found.")
		return
	}
	if err != nil {
		api.logger.Error("load listing for order", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to place order.")
		return
	}
	if item.Status != "active" {
		writeError(w, http.StatusConflict, "listing_unavailable", "This listing is no longer available.")
		return
	}
	if item.Seller.ID == account.ID {
		writeError(w, http.StatusBadRequest, "self_order", "You cannot order your own listing.")
		return
	}
	if payload.Quantity > item.Slabs {
		writeError(w, http.StatusConflict, "not_enough_slabs", "There are not enough slabs left.")
		return
	}

	slabArea := item.Dimensions.Width * item.Dimensions.Height / 10000
	subtotal := item.Price * float64(payload.Quantity)
	if item.PriceUnit == "sqm" {
		subtotal = item.Price * slabArea * float64(payload.Quantity)
	}
	subtotal = math.Round(subtotal*100) / 100
	id, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to place order.")
		return
	}
	reference := fmt.Sprintf("ORD-%d-%s", time.Now().Year(), strings.ToUpper(strings.ReplaceAll(id[:6], "-", "")))
	var image *string
	if len(item.Images) > 0 {
		image = &item.Images[0]
	}
	snapshot := orderListingSnapshot{
		ID: item.ID, Title: item.Title, Material: item.Material,
		Image: image, Dimensions: item.Dimensions,
	}
	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to place order.")
		return
	}

	newStatus := "active"
	if item.Slabs-payload.Quantity == 0 {
		newStatus = "sold"
	}
	if _, err := tx.Exec(r.Context(), "UPDATE listings SET slabs=$2, status=$3, updated_at=NOW() WHERE id=$1", item.ID, item.Slabs-payload.Quantity, newStatus); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to reserve slabs.")
		return
	}
	_, err = tx.Exec(r.Context(), `
		INSERT INTO orders (id, reference, listing_id, listing_snapshot, quantity, unit_price,
		  price_unit, currency, subtotal, shipping_cost, total, buyer_id, seller_id,
		  shipping_address, notes)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,0,$9,$10,$11,$12,$13)`,
		id, reference, item.ID, snapshotJSON, payload.Quantity, item.Price, item.PriceUnit,
		item.Currency, subtotal, account.ID, item.Seller.ID, address, payload.Notes,
	)
	if err != nil {
		api.logger.Error("insert order", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to place order.")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		api.logger.Error("commit order", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to place order.")
		return
	}

	created := order{
		ID: id, Reference: reference, Listing: snapshot, Quantity: payload.Quantity,
		UnitPrice: item.Price, PriceUnit: item.PriceUnit, Currency: item.Currency,
		Subtotal: subtotal, ShippingCost: 0, Total: subtotal, Status: "pending",
		Buyer:           orderParty{ID: account.ID, Name: account.Name, Company: account.Company},
		Seller:          orderParty{ID: item.Seller.ID, Name: item.Seller.Name, Company: item.Seller.Company},
		ShippingAddress: &address, Notes: payload.Notes, CreatedAt: time.Now().UTC(),
	}
	writeJSON(w, http.StatusCreated, created)
}

// List orders endpoint with optional role filter (buyer or seller)
func (api *API) listOrders(w http.ResponseWriter, r *http.Request) {
	account := authenticatedUser(r)
	role := r.URL.Query().Get("role")
	if role == "" {
		role = "buyer"
	}
	if role != "buyer" && role != "seller" {
		writeError(w, http.StatusBadRequest, "invalid_role", "Order role must be buyer or seller.")
		return
	}
	column := "buyer_id"
	if role == "seller" {
		column = "seller_id"
	}
	rows, err := api.db.Query(r.Context(), fmt.Sprintf(`
		SELECT o.id, o.reference, o.listing_snapshot, o.quantity, o.unit_price, o.price_unit,
		       o.currency, o.subtotal, o.shipping_cost, o.total, o.status,
		       b.id, b.name, b.company, s.id, s.name, s.company,
		       o.shipping_address, o.notes, o.created_at, o.updated_at
		FROM orders o JOIN users b ON b.id=o.buyer_id JOIN users s ON s.id=o.seller_id
		WHERE o.%s=$1 ORDER BY o.created_at DESC`, column), account.ID)
	if err != nil {
		api.logger.Error("list orders", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to load orders.")
		return
	}
	defer rows.Close()
	items := make([]order, 0)
	for rows.Next() {
		var item order
		var snapshotJSON []byte
		if err := rows.Scan(
			&item.ID, &item.Reference, &snapshotJSON, &item.Quantity, &item.UnitPrice,
			&item.PriceUnit, &item.Currency, &item.Subtotal, &item.ShippingCost,
			&item.Total, &item.Status, &item.Buyer.ID, &item.Buyer.Name, &item.Buyer.Company,
			&item.Seller.ID, &item.Seller.Name, &item.Seller.Company, &item.ShippingAddress,
			&item.Notes, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read orders.")
			return
		}
		if err := json.Unmarshal(snapshotJSON, &item.Listing); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read orders.")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to read orders.")
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// Update order status request payload
type updateOrderStatusPayload struct {
	Status string `json:"status"`
}

func (api *API) updateOrderStatus(w http.ResponseWriter, r *http.Request) {
	var payload updateOrderStatusPayload
	if err := decodeJSON(w, r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON.")
		return
	}
	if !validateEnum(payload.Status, "pending", "confirmed", "in_production", "shipped", "delivered", "cancelled") {
		writeError(w, http.StatusBadRequest, "invalid_status", "Unknown order status.")
		return
	}
	account := authenticatedUser(r)
	tx, err := api.db.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to update order.")
		return
	}
	defer tx.Rollback(r.Context())
	var currentStatus, buyerID, sellerID, listingID string
	var quantity int
	err = tx.QueryRow(r.Context(), "SELECT status, buyer_id, seller_id, listing_id, quantity FROM orders WHERE id=$1 FOR UPDATE", r.PathValue("id")).Scan(&currentStatus, &buyerID, &sellerID, &listingID, &quantity)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "order_not_found", "Order not found.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to update order.")
		return
	}
	if account.ID != buyerID && account.ID != sellerID && account.Role != "admin" {
		writeError(w, http.StatusForbidden, "forbidden", "You cannot update this order.")
		return
	}
	allowed := false
	switch payload.Status {
	case "cancelled":
		allowed = currentStatus == "pending" && (account.ID == buyerID || account.ID == sellerID || account.Role == "admin")
	case "confirmed":
		allowed = currentStatus == "pending" && (account.ID == sellerID || account.Role == "admin")
	case "in_production":
		allowed = currentStatus == "confirmed" && (account.ID == sellerID || account.Role == "admin")
	case "shipped":
		allowed = currentStatus == "in_production" && (account.ID == sellerID || account.Role == "admin")
	case "delivered":
		allowed = currentStatus == "shipped" && (account.ID == buyerID || account.Role == "admin")
	}
	if !allowed {
		writeError(w, http.StatusConflict, "invalid_transition", "This order cannot move to the requested status.")
		return
	}
	if _, err = tx.Exec(r.Context(), "UPDATE orders SET status=$2, updated_at=NOW() WHERE id=$1", r.PathValue("id"), payload.Status); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to update order.")
		return
	}
	if payload.Status == "cancelled" {
		if _, err = tx.Exec(r.Context(), `
			UPDATE listings SET slabs=slabs+$2,
			       status=CASE WHEN status='sold' THEN 'active' ELSE status END,
			       updated_at=NOW()
			WHERE id=$1 AND status <> 'archived'`, listingID, quantity); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "Unable to release reserved slabs.")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to update order.")
		return
	}

	var item order
	var snapshotJSON []byte
	err = api.db.QueryRow(r.Context(), `
		SELECT o.id,o.reference,o.listing_snapshot,o.quantity,o.unit_price,o.price_unit,
		       o.currency,o.subtotal,o.shipping_cost,o.total,o.status,
		       b.id,b.name,b.company,s.id,s.name,s.company,o.shipping_address,o.notes,o.created_at,o.updated_at
		FROM orders o JOIN users b ON b.id=o.buyer_id JOIN users s ON s.id=o.seller_id WHERE o.id=$1`, r.PathValue("id")).Scan(
		&item.ID, &item.Reference, &snapshotJSON, &item.Quantity, &item.UnitPrice,
		&item.PriceUnit, &item.Currency, &item.Subtotal, &item.ShippingCost, &item.Total,
		&item.Status, &item.Buyer.ID, &item.Buyer.Name, &item.Buyer.Company,
		&item.Seller.ID, &item.Seller.Name, &item.Seller.Company, &item.ShippingAddress,
		&item.Notes, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil || json.Unmarshal(snapshotJSON, &item.Listing) != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Unable to load updated order.")
		return
	}
	writeJSON(w, http.StatusOK, item)
}
