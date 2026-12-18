package server

import "time"

type user struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Phone     *string   `json:"phone,omitempty"`
	Company   *string   `json:"company,omitempty"`
	VATNumber *string   `json:"vatNumber,omitempty"`
	Website   *string   `json:"website,omitempty"`
	Bio       *string   `json:"bio,omitempty"`
	City      *string   `json:"city,omitempty"`
	Country   *string   `json:"country,omitempty"`
	AvatarURL *string   `json:"avatarUrl,omitempty"`
	Verified  bool      `json:"verified"`
	CreatedAt time.Time `json:"createdAt"`
}

type sellerSummary struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Company  *string     `json:"company,omitempty"`
	Location geoLocation `json:"location"`
	Verified bool        `json:"verified"`
}

type geoLocation struct {
	City    string `json:"city"`
	Country string `json:"country"`
}

type dimensions struct {
	Width     float64 `json:"width"`
	Height    float64 `json:"height"`
	Thickness float64 `json:"thickness"`
}

type listingDocument struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SizeKB int    `json:"sizeKb,omitempty"`
}

type listing struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Material    string            `json:"material"`
	Category    string            `json:"category"`
	Finish      string            `json:"finish"`
	Origin      *string           `json:"origin,omitempty"`
	BlockNumber *string           `json:"blockNumber,omitempty"`
	BookMatched bool              `json:"bookMatched"`
	Dimensions  dimensions        `json:"dimensions"`
	Slabs       int               `json:"slabs"`
	Price       float64           `json:"price"`
	PriceUnit   string            `json:"priceUnit"`
	Currency    string            `json:"currency"`
	Negotiable  bool              `json:"negotiable"`
	Location    geoLocation       `json:"location"`
	Description *string           `json:"description,omitempty"`
	Images      []string          `json:"images"`
	Documents   []listingDocument `json:"documents,omitempty"`
	Seller      sellerSummary     `json:"seller"`
	Status      string            `json:"status"`
	Featured    bool              `json:"featured"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   *time.Time        `json:"updatedAt,omitempty"`
}

type listingPage struct {
	Items    []listing `json:"items"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
}

type orderParty struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Company *string `json:"company,omitempty"`
}

type orderListingSnapshot struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Material   string     `json:"material"`
	Image      *string    `json:"image,omitempty"`
	Dimensions dimensions `json:"dimensions"`
}

type order struct {
	ID              string               `json:"id"`
	Reference       string               `json:"reference"`
	Listing         orderListingSnapshot `json:"listing"`
	Quantity        int                  `json:"quantity"`
	UnitPrice       float64              `json:"unitPrice"`
	PriceUnit       string               `json:"priceUnit"`
	Currency        string               `json:"currency"`
	Subtotal        float64              `json:"subtotal"`
	ShippingCost    float64              `json:"shippingCost"`
	Total           float64              `json:"total"`
	Status          string               `json:"status"`
	Buyer           orderParty           `json:"buyer"`
	Seller          orderParty           `json:"seller"`
	ShippingAddress *string              `json:"shippingAddress,omitempty"`
	Notes           *string              `json:"notes,omitempty"`
	CreatedAt       time.Time            `json:"createdAt"`
	UpdatedAt       *time.Time           `json:"updatedAt,omitempty"`
}

type authResponse struct {
	Token string `json:"token"`
	User  user   `json:"user"`
}
