package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSide   = errors.New("invalid order side")
	ErrInvalidPrice  = errors.New("invalid order price")
	ErrInvalidQty    = errors.New("invalid order quantity")
	ErrPlayerLimit   = errors.New("player open order limit reached")
	ErrSideCapacity  = errors.New("side capacity reached")
	ErrOrderNotFound = errors.New("order not found")
	ErrNotOrderOwner = errors.New("order belongs to another player")
	ErrUnknownTrade  = errors.New("unknown trade")
)

// MaxOpenOrdersPerPlayer 是同一玩家在一本订单簿上的未成交挂单上限。
const MaxOpenOrdersPerPlayer = 8

// MaxOpenOrdersPerSide 是买单或卖单单边的未成交挂单容量。
const MaxOpenOrdersPerSide = 64

// MaxTradesPerMatch 是单轮撮合允许产生的成交笔数预算。
const MaxTradesPerMatch = 32

// ItemID 标识一件被拍卖的物品。
type ItemID string

// OrderID 标识一笔挂单。
type OrderID string

// TradeID 标识一笔成交。
type TradeID string

// PlayerID 标识一名玩家。
type PlayerID string

// UnixMilli 是毫秒时间戳。
type UnixMilli int64

// Side 是挂单方向。
type Side string

const (
	// SideBuy 是买单方向。
	SideBuy Side = "buy"
	// SideSell 是卖单方向。
	SideSell Side = "sell"
)

// Order 是一笔待挂出的订单请求。
type Order struct {
	Player   PlayerID
	Side     Side
	Price    int64
	Qty      int64
	PlacedAt UnixMilli
}

// AuctionOrder 是一笔挂单在簿内的完整记录。
type AuctionOrder struct {
	ID        OrderID
	Player    PlayerID
	Side      Side
	Price     int64
	Qty       int64
	Remaining int64
	PlacedAt  UnixMilli
	Seq       int64
}

// Trade 是一笔撮合结果。
type Trade struct {
	ID        TradeID
	Item      ItemID
	BidOrder  OrderID
	AskOrder  OrderID
	BidPlayer PlayerID
	AskPlayer PlayerID
	Price     int64
	Qty       int64
	At        UnixMilli
}

// Bid 是买方的价格档位。
type Bid struct {
	Price  int64
	Qty    int64
	Orders int
}

// Ask 是卖方的价格档位。
type Ask struct {
	Price  int64
	Qty    int64
	Orders int
}

// DepthView 是订单簿两侧的深度快照。
type DepthView struct {
	Bids []Bid
	Asks []Ask
}

// OrderBook 是一本按物品隔离的订单簿。
type OrderBook struct {
	item ItemID
}

// NewOrderBook 为一件物品建立订单簿。
func NewOrderBook(item ItemID) *OrderBook {
	return &OrderBook{item: item}
}

// Item 返回订单簿所属的物品。
func (b *OrderBook) Item() ItemID {
	return b.item
}

// Place 挂出一笔订单并返回订单标识。
func (b *OrderBook) Place(order Order) (OrderID, error) {
	return "", errNotImplemented
}

// Cancel 撤销一笔尚未完全成交的订单。
func (b *OrderBook) Cancel(id OrderID, player PlayerID) error {
	return errNotImplemented
}

// Match 按价格与时间优先撮合并返回本轮成交。
func (b *OrderBook) Match(now UnixMilli, limit int) []Trade {
	return nil
}

// Best 返回最高买价与最低卖价。
func (b *OrderBook) Best() (bid Bid, ask Ask, ok bool) {
	return Bid{}, Ask{}, false
}

// Depth 返回前 n 档深度。
func (b *OrderBook) Depth(n int) DepthView {
	return DepthView{}
}

// Settle 对一笔成交落账。
func (b *OrderBook) Settle(id TradeID) error {
	return errNotImplemented
}

// OpenOrders 返回某玩家仍挂在簿上的订单。
func (b *OrderBook) OpenOrders(player PlayerID) []OrderID {
	return nil
}

// Remaining 返回一笔订单的剩余数量。
func (b *OrderBook) Remaining(id OrderID) (int64, bool) {
	return 0, false
}

// Lookup 返回一笔订单在簿内的完整记录。
func (b *OrderBook) Lookup(id OrderID) (AuctionOrder, bool) {
	return AuctionOrder{}, false
}

// Settled 返回已落账的成交笔数。
func (b *OrderBook) Settled() int {
	return 0
}

// Pending 返回已成交但尚未落账的笔数。
func (b *OrderBook) Pending() int {
	return 0
}
