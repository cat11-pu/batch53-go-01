package task

import (
	"errors"
	"sort"
	"strconv"
	"sync"
)

var (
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

type priceLevel struct {
	price  int64
	orders []*AuctionOrder
}

type tradeRecord struct {
	trade   Trade
	settled bool
}

// OrderBook 是一本按物品隔离的订单簿。
type OrderBook struct {
	mu       sync.Mutex
	item     ItemID
	seq      int64
	tradeSeq int64

	orders       map[OrderID]*AuctionOrder
	openByPlayer map[PlayerID]map[OrderID]struct{}
	openBySide   map[Side]int
	bids         []*priceLevel
	asks         []*priceLevel

	trades  map[TradeID]*tradeRecord
	settled int
	pending int
}

// NewOrderBook 为一件物品建立订单簿。
func NewOrderBook(item ItemID) *OrderBook {
	return &OrderBook{
		item:         item,
		orders:       make(map[OrderID]*AuctionOrder),
		openByPlayer: make(map[PlayerID]map[OrderID]struct{}),
		openBySide:   make(map[Side]int),
		trades:       make(map[TradeID]*tradeRecord),
	}
}

// Item 返回订单簿所属的物品。
func (b *OrderBook) Item() ItemID {
	return b.item
}

// Place 挂出一笔订单并返回订单标识。
func (b *OrderBook) Place(order Order) (OrderID, error) {
	if order.Side != SideBuy && order.Side != SideSell {
		return "", ErrInvalidSide
	}
	if order.Price <= 0 {
		return "", ErrInvalidPrice
	}
	if order.Qty <= 0 {
		return "", ErrInvalidQty
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.openByPlayer[order.Player]) >= MaxOpenOrdersPerPlayer {
		return "", ErrPlayerLimit
	}
	if b.openBySide[order.Side] >= MaxOpenOrdersPerSide {
		return "", ErrSideCapacity
	}

	b.seq++
	id := OrderID(string(b.item) + "-order-" + strconv.FormatInt(b.seq, 10))
	record := &AuctionOrder{
		ID:        id,
		Player:    order.Player,
		Side:      order.Side,
		Price:     order.Price,
		Qty:       order.Qty,
		Remaining: order.Qty,
		PlacedAt:  order.PlacedAt,
		Seq:       b.seq,
	}

	b.orders[id] = record
	playerOrders := b.openByPlayer[order.Player]
	if playerOrders == nil {
		playerOrders = make(map[OrderID]struct{})
		b.openByPlayer[order.Player] = playerOrders
	}
	playerOrders[id] = struct{}{}
	b.openBySide[order.Side]++
	b.addOrder(record)

	return id, nil
}

// Cancel 撤销一笔尚未完全成交的订单。
func (b *OrderBook) Cancel(id OrderID, player PlayerID) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	order, ok := b.orders[id]
	if !ok || order.Remaining <= 0 {
		return ErrOrderNotFound
	}
	if order.Player != player {
		return ErrNotOrderOwner
	}

	b.removeOrder(order)
	return nil
}

// Match 按价格与时间优先撮合并返回本轮成交。
func (b *OrderBook) Match(now UnixMilli, limit int) []Trade {
	if limit <= 0 {
		return nil
	}
	if limit > MaxTradesPerMatch {
		limit = MaxTradesPerMatch
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	var trades []Trade
	for len(trades) < limit && len(b.bids) > 0 && len(b.asks) > 0 {
		bidLevel := b.bids[0]
		askLevel := b.asks[0]
		if bidLevel.price < askLevel.price {
			break
		}

		bid := bidLevel.orders[0]
		ask := askLevel.orders[0]
		// Self trades are left untouched on the book rather than moving value
		// between two accounts owned by the same player.
		if bid.Player == ask.Player {
			break
		}

		qty := bid.Remaining
		if ask.Remaining < qty {
			qty = ask.Remaining
		}
		if qty <= 0 {
			break
		}

		price := ask.Price
		if orderBefore(bid, ask) {
			price = bid.Price
		}

		b.tradeSeq++
		trade := Trade{
			ID:        TradeID(string(b.item) + "-trade-" + strconv.FormatInt(b.tradeSeq, 10)),
			Item:      b.item,
			BidOrder:  bid.ID,
			AskOrder:  ask.ID,
			BidPlayer: bid.Player,
			AskPlayer: ask.Player,
			Price:     price,
			Qty:       qty,
			At:        now,
		}
		b.trades[trade.ID] = &tradeRecord{trade: trade}
		b.pending++
		trades = append(trades, trade)

		bid.Remaining -= qty
		ask.Remaining -= qty
		if bid.Remaining == 0 {
			b.releaseOrder(bid)
		}
		if ask.Remaining == 0 {
			b.releaseOrder(ask)
		}
	}

	return trades
}

// Best 返回最高买价与最低卖价。
func (b *OrderBook) Best() (bid Bid, ask Ask, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.bids) > 0 {
		bid = bidSummary(b.bids[0])
	}
	if len(b.asks) > 0 {
		ask = askSummary(b.asks[0])
	}
	return bid, ask, len(b.bids) > 0 && len(b.asks) > 0
}

// Depth 返回前 n 档深度。
func (b *OrderBook) Depth(n int) DepthView {
	var view DepthView
	if n <= 0 {
		return view
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	bidCount := n
	if bidCount > len(b.bids) {
		bidCount = len(b.bids)
	}
	for i := 0; i < bidCount; i++ {
		view.Bids = append(view.Bids, bidSummary(b.bids[i]))
	}

	askCount := n
	if askCount > len(b.asks) {
		askCount = len(b.asks)
	}
	for i := 0; i < askCount; i++ {
		view.Asks = append(view.Asks, askSummary(b.asks[i]))
	}

	return view
}

// Settle 对一笔成交落账。
func (b *OrderBook) Settle(id TradeID) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	trade, ok := b.trades[id]
	if !ok {
		return ErrUnknownTrade
	}
	if trade.settled {
		return nil
	}

	trade.settled = true
	b.settled++
	b.pending--
	return nil
}

// OpenOrders 返回某玩家仍挂在簿上的订单。
func (b *OrderBook) OpenOrders(player PlayerID) []OrderID {
	b.mu.Lock()
	defer b.mu.Unlock()

	open := b.openByPlayer[player]
	if len(open) == 0 {
		return nil
	}

	ids := make([]OrderID, 0, len(open))
	for id := range open {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return b.orders[ids[i]].Seq < b.orders[ids[j]].Seq
	})
	return ids
}

// Remaining 返回一笔订单的剩余数量。
func (b *OrderBook) Remaining(id OrderID) (int64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	order, ok := b.orders[id]
	if !ok || order.Remaining <= 0 {
		return 0, false
	}
	return order.Remaining, true
}

// Lookup 返回一笔订单在簿内的完整记录。
func (b *OrderBook) Lookup(id OrderID) (AuctionOrder, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	order, ok := b.orders[id]
	if !ok || order.Remaining <= 0 {
		return AuctionOrder{}, false
	}
	return *order, true
}

// Settled 返回已落账的成交笔数。
func (b *OrderBook) Settled() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.settled
}

// Pending 返回已成交但尚未落账的笔数。
func (b *OrderBook) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pending
}

func (b *OrderBook) addOrder(order *AuctionOrder) {
	if order.Side == SideBuy {
		index := sort.Search(len(b.bids), func(i int) bool {
			return b.bids[i].price <= order.Price
		})
		if index < len(b.bids) && b.bids[index].price == order.Price {
			insertOrder(b.bids[index], order)
			return
		}

		b.bids = append(b.bids, nil)
		copy(b.bids[index+1:], b.bids[index:])
		b.bids[index] = &priceLevel{price: order.Price, orders: []*AuctionOrder{order}}
		return
	}

	index := sort.Search(len(b.asks), func(i int) bool {
		return b.asks[i].price >= order.Price
	})
	if index < len(b.asks) && b.asks[index].price == order.Price {
		insertOrder(b.asks[index], order)
		return
	}

	b.asks = append(b.asks, nil)
	copy(b.asks[index+1:], b.asks[index:])
	b.asks[index] = &priceLevel{price: order.Price, orders: []*AuctionOrder{order}}
}

func insertOrder(level *priceLevel, order *AuctionOrder) {
	index := sort.Search(len(level.orders), func(i int) bool {
		return !orderBefore(level.orders[i], order)
	})
	level.orders = append(level.orders, nil)
	copy(level.orders[index+1:], level.orders[index:])
	level.orders[index] = order
}

func orderBefore(a, b *AuctionOrder) bool {
	if a.PlacedAt != b.PlacedAt {
		return a.PlacedAt < b.PlacedAt
	}
	return a.Seq < b.Seq
}

func (b *OrderBook) removeOrder(order *AuctionOrder) {
	order.Remaining = 0
	if order.Side == SideBuy {
		b.removeBidOrder(order)
	} else {
		b.removeAskOrder(order)
	}
	b.releaseSlot(order)
}

func (b *OrderBook) releaseOrder(order *AuctionOrder) {
	if order.Side == SideBuy {
		b.removeBidOrder(order)
	} else {
		b.removeAskOrder(order)
	}
	b.releaseSlot(order)
}

func (b *OrderBook) removeBidOrder(order *AuctionOrder) {
	index := sort.Search(len(b.bids), func(i int) bool {
		return b.bids[i].price <= order.Price
	})
	if index >= len(b.bids) || b.bids[index].price != order.Price {
		return
	}

	level := b.bids[index]
	removeOrderFromLevel(level, order.ID)
	if len(level.orders) == 0 {
		copy(b.bids[index:], b.bids[index+1:])
		b.bids[len(b.bids)-1] = nil
		b.bids = b.bids[:len(b.bids)-1]
	}
}

func (b *OrderBook) removeAskOrder(order *AuctionOrder) {
	index := sort.Search(len(b.asks), func(i int) bool {
		return b.asks[i].price >= order.Price
	})
	if index >= len(b.asks) || b.asks[index].price != order.Price {
		return
	}

	level := b.asks[index]
	removeOrderFromLevel(level, order.ID)
	if len(level.orders) == 0 {
		copy(b.asks[index:], b.asks[index+1:])
		b.asks[len(b.asks)-1] = nil
		b.asks = b.asks[:len(b.asks)-1]
	}
}

func removeOrderFromLevel(level *priceLevel, id OrderID) {
	for i, order := range level.orders {
		if order.ID != id {
			continue
		}
		copy(level.orders[i:], level.orders[i+1:])
		level.orders[len(level.orders)-1] = nil
		level.orders = level.orders[:len(level.orders)-1]
		return
	}
}

func (b *OrderBook) releaseSlot(order *AuctionOrder) {
	if playerOrders := b.openByPlayer[order.Player]; playerOrders != nil {
		delete(playerOrders, order.ID)
		if len(playerOrders) == 0 {
			delete(b.openByPlayer, order.Player)
		}
	}
	b.openBySide[order.Side]--
}

func bidSummary(level *priceLevel) Bid {
	var qty int64
	for _, order := range level.orders {
		qty += order.Remaining
	}
	return Bid{Price: level.price, Qty: qty, Orders: len(level.orders)}
}

func askSummary(level *priceLevel) Ask {
	var qty int64
	for _, order := range level.orders {
		qty += order.Remaining
	}
	return Ask{Price: level.price, Qty: qty, Orders: len(level.orders)}
}
