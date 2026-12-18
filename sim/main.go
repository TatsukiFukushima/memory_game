// 神経衰弱の COM 同士の対戦シミュレーター。
//
// 基本のロジックはブラウザ版 (main.js) の COM「つよい」と同じ。
//   - めくられたカードを comMemoryRate の確率で覚える（つよい = 1.0 で全部覚える）
//   - 覚えている中にペアがあればその片方、なければ覚えていないカードをめくる
//   - 2枚目は、1枚目の相方を覚えていればそれ
//   - 相方を覚えていなければ、ロジックごとの chooseKnown で
//     「未知のカード」と「既知のカード」のどちらをめくるか決める
//
// ロジック（-p1, -p2 で指定）:
//
//	strong  つよい。常に未知のカードをめくる（ブラウザ版と同じ）
//	select   選択あり。chooseKnownTable（手で書き換える表）の判断で既知のカードもめくる
//	optimal  最適。動的計画法で求めた表（optimalTable）で判断する
//	exploit  strong 狩り。相手が常に未知をめくる前提の動的計画法で求めた表（exploitTable）で判断する
//	checker  市松模様。pairs + known が奇数なら既知をめくる（人間でも覚えられる単純な規則）
//	random   ランダム。2枚目に既知か未知かを 50% ずつで選ぶ（パスはしない）
//	pass     GTO＋パス。手番の始めに「ペア数 − 既知 = 1」かつ「ペア数 ≥ 5」なら、既知のカードを2枚めくる
//	         （ブラウザ版の GOD と同じ）。パスが3回続くと3回目にパスした方の負けなので、3回目のパスはしない
//
// 使い方:
//
//	go run sim/main.go                         # 1ゲーム、手順を全部表示
//	go run sim/main.go -n 10000 -q             # 1万ゲーム、集計だけ表示
//	go run sim/main.go -p1 select -p2 strong   # 対戦するロジックを指定
//	go run sim/main.go -seed 42                # 乱数のシードを固定して再現
//	go run sim/main.go -table optimal          # DP で求めた表を表示（optimal / exploit / checker）
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
)

const (
	rankCount = 13 // 1〜13
	totalPair = rankCount

	// COM の強さ = めくられたカードを覚える確率（main.js の COM_MEMORY_RATES.strong）
	comMemoryRate = 1.0
)

var suits = []string{"♥", "♠"} // 各数字を2枚ずつ

// ===== ロジック =====

// chooseKnownFunc は、1枚目の相方を覚えていないときに、2枚目をどちらからめくるか決める。
//
//	total: 場に残っているカードの枚数（めくった1枚目も含む）
//	known: そのうち中身を覚えているカードの枚数（めくった1枚目も含む）
//	rng:   ランダムに選ぶロジック用の乱数（ゲームと同じもの。シードで再現できるように）
//
// true なら既知のカード（ペアにはならないが、相手に新しい情報を与えない）、
// false なら未知のカード（ペアになるかもしれないが、外れると相手に情報を与える）をめくる。
type chooseKnownFunc func(rng *rand.Rand, total, known int) bool

// shouldPassFunc は、手番の始め（覚えている中にペアがないとき）に、
// 既知のカードを2枚めくって手番を渡す（パスする）か決める。nil ならパスしない。
//
//	pairs: 場に残っているペア数
//	known: 場に残っているカードのうち、中身を覚えている枚数
type shouldPassFunc func(pairs, known int) bool

type logic struct {
	name        string
	chooseKnown chooseKnownFunc
	shouldPass  shouldPassFunc
}

var logics = map[string]logic{
	"strong":  {name: "つよい", chooseKnown: chooseKnownNever},
	"select":  {name: "選択あり", chooseKnown: chooseKnownSelect},
	"optimal": {name: "最適（DP）", chooseKnown: chooseKnownOptimal},
	"exploit": {name: "strong 狩り（DP）", chooseKnown: chooseKnownExploit},
	"checker": {name: "市松模様", chooseKnown: chooseKnownChecker},
	"random":  {name: "ランダム", chooseKnown: chooseKnownRandom},
	"pass":    {name: "GTO＋パス", chooseKnown: chooseKnownOptimal, shouldPass: passWhenOneShort},
}

// 常に未知のカードをめくる（ブラウザ版「つよい」と同じ）
func chooseKnownNever(_ *rand.Rand, total, known int) bool {
	return false
}

// 既知か未知かを 50% ずつで選ぶ
func chooseKnownRandom(rng *rand.Rand, total, known int) bool {
	return rng.IntN(2) == 0
}

// 選択ありロジックの判断表。ここを書き換えて試す。
//
//	chooseKnownTable[pairs][known]
//	  pairs = total / 2 : 場に残っているペア数（1〜13）
//	  known             : 中身を覚えている枚数（1〜pairs。めくった1枚目も含む）
//	  値                : 0 = 未知のカードをめくる, 1 = 既知のカードをめくる
//
// 覚える確率 1.0 では known は 1〜pairs の範囲にしかならないので、
// pairs = 0 の行、known = 0 の列、known > pairs の欄は使われない。
// known = 1 は既知のカードが1枚目しかないので、値に関係なく未知をめくる。
//
// 今の値は GTO: 動的計画法（computeOptimalTable）で求めた、相手も最善を尽くす前提で
// 平均枚数差を最大にする表（-table の出力をそのまま写したもの）。
// 使われない欄は 0 にしてある。
var chooseKnownTable = [totalPair + 1][totalPair + 1]uint8{
	//   known:  0  1  2  3  4  5  6  7  8  9 10 11 12 13
	/* pairs  0 */ {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, // 使わない
	/* pairs  1 */ {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  2 */ {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  3 */ {0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  4 */ {0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  5 */ {0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  6 */ {0, 0, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  7 */ {0, 0, 0, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0},
	/* pairs  8 */ {0, 0, 1, 0, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0},
	/* pairs  9 */ {0, 0, 1, 1, 1, 1, 1, 0, 1, 0, 0, 0, 0, 0},
	/* pairs 10 */ {0, 0, 0, 1, 0, 1, 0, 1, 0, 1, 0, 0, 0, 0},
	/* pairs 11 */ {0, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 0, 0},
	/* pairs 12 */ {0, 0, 0, 1, 0, 1, 1, 1, 0, 1, 0, 1, 0, 0},
	/* pairs 13 */ {0, 0, 1, 0, 1, 0, 1, 1, 1, 0, 1, 0, 1, 0},
}

func chooseKnownSelect(_ *rand.Rand, total, known int) bool {
	pairs := total / 2
	if pairs < 1 || pairs > totalPair || known < 0 || known > totalPair {
		panic(fmt.Sprintf("chooseKnownTable の範囲外です: total=%d, known=%d", total, known))
	}
	return chooseKnownTable[pairs][known] == 1
}

// ===== 動的計画法で最適な表を求める =====
//
// 両者とも全部を覚えている（覚える確率 1.0）なら、手番の人から見た局面は
//
//	n: 場に残っているペア数
//	k: 中身を知っているカードの枚数（全部違う数字で、相方はどれも未知）
//
// だけで決まる。value[n][k] を「手番の人の取り枚数 − 相手の取り枚数」の期待値として、
// n の小さい局面から順に求める。
//
// 1手の流れ（未知のカード u = 2n − k 枚）:
//
//	1枚目に未知のカードをめくる
//	  確率 k/u        既知のカードの相方 → ペアを取り、自分の番で (n−1, k−1)
//	  確率 (u−k)/u    新しい数字 → 2枚目をどちらからめくるか選ぶ
//	    既知をめくる   外れ → 相手の番で (n, k+1)
//	    未知をめくる   残りの未知 r = u−1 枚
//	      確率 1/r       1枚目の相方 → ペアを取り、自分の番で (n−1, k)
//	      確率 k/r       既知のカードの相方 → 外れ。相手がそのペアを取り、相手の番で (n−1, k)
//	      確率 (r−1−k)/r 新しい数字 → 外れ。相手の番で (n, k+2)
//
// 期待値の大きい方を選んだ結果を、chooseKnownTable と同じ形の表にする。
// （表の known は、めくった1枚目も含めた k+1）
var optimalTable, optimalValue = computeOptimalTable()

func computeOptimalTable() (table [totalPair + 1][totalPair + 1]uint8, value [totalPair + 1][totalPair + 2]float64) {
	// 同点のときは未知をめくる（strong と同じ）。浮動小数点の誤差で表が揺れないようにする
	const eps = 1e-12

	for n := 1; n <= totalPair; n++ {
		// value[n][k] は value[n][k+1], value[n][k+2] を使うので、k の大きい方から求める
		for k := n; k >= 0; k-- {
			u := float64(2*n - k)
			kf := float64(k)

			v := 0.0
			if k > 0 {
				v += kf / u * (2 + value[n-1][k-1])
			}
			if pNew := (u - kf) / u; pNew > 0 {
				r := u - 1
				unknown := 1/r*(2+value[n-1][k]) - kf/r*(2+value[n-1][k])
				if k+2 <= n {
					unknown -= (r - 1 - kf) / r * value[n][k+2]
				}

				best := unknown
				if k > 0 { // 既知のカードがなければ、既知はめくれない
					known := -value[n][k+1]
					if known > unknown+eps {
						best = known
						table[n][k+1] = 1
					}
				}
				v += pNew * best
			}
			value[n][k] = v
		}
	}
	return table, value
}

func chooseKnownOptimal(_ *rand.Rand, total, known int) bool {
	pairs := total / 2
	if pairs < 1 || pairs > totalPair || known < 0 || known > totalPair {
		panic(fmt.Sprintf("optimalTable の範囲外です: total=%d, known=%d", total, known))
	}
	return optimalTable[pairs][known] == 1
}

// ===== 相手が常に未知をめくる（strong）前提の動的計画法 =====
//
// 局面 (n, k) の意味と1手の流れは computeOptimalTable と同じ。
// 相手の手が固定なので、手番ごとに値を分けて持つ（どちらも「自分 − 相手」の枚数差の期待値）。
//
//	mine[n][k]   自分の番の局面。既知／未知のうち期待値の大きい方を選ぶ
//	theirs[n][k] 相手の番の局面。相手は必ず未知をめくる
//
// 相手の番で、相手の2枚目が「既知のカードの相方」だった場合は、
// 次の自分の番でそのペアを取り、(n−1, k) から自分の番が続く。
var exploitTable, exploitMine, exploitTheirs = computeExploitTable()

func computeExploitTable() (
	table [totalPair + 1][totalPair + 1]uint8,
	mine, theirs [totalPair + 1][totalPair + 2]float64,
) {
	const eps = 1e-12

	for n := 1; n <= totalPair; n++ {
		// どちらも [n][k+1], [n][k+2] しか使わないので、k の大きい方から求める
		for k := n; k >= 0; k-- {
			u := float64(2*n - k)
			kf := float64(k)
			pNew := (u - kf) / u

			// 1枚目が既知のカードの相方だった場合（ペアを取って同じ人の番が続く）
			vMine, vTheirs := 0.0, 0.0
			if k > 0 {
				vMine += kf / u * (2 + mine[n-1][k-1])
				vTheirs += kf / u * (-2 + theirs[n-1][k-1])
			}

			if pNew > 0 {
				r := u - 1
				pPair, pKnown, pNew2 := 1/r, kf/r, (r-1-kf)/r

				// 自分の番: 2枚目に未知をめくった場合
				mineUnknown := pPair*(2+mine[n-1][k]) + pKnown*(-2+theirs[n-1][k])
				// 相手の番: 相手は必ず未知をめくる
				theirsUnknown := pPair*(-2+theirs[n-1][k]) + pKnown*(2+mine[n-1][k])
				if pNew2 > 0 {
					mineUnknown += pNew2 * theirs[n][k+2]
					theirsUnknown += pNew2 * mine[n][k+2]
				}

				best := mineUnknown
				if k > 0 { // 既知のカードがなければ、既知はめくれない
					if mineKnown := theirs[n][k+1]; mineKnown > mineUnknown+eps {
						best = mineKnown
						table[n][k+1] = 1
					}
				}
				vMine += pNew * best
				vTheirs += pNew * theirsUnknown
			}
			mine[n][k] = vMine
			theirs[n][k] = vTheirs
		}
	}
	return table, mine, theirs
}

func chooseKnownExploit(_ *rand.Rand, total, known int) bool {
	pairs := total / 2
	if pairs < 1 || pairs > totalPair || known < 0 || known > totalPair {
		panic(fmt.Sprintf("exploitTable の範囲外です: total=%d, known=%d", total, known))
	}
	return exploitTable[pairs][known] == 1
}

// ===== 市松模様の表 =====
//
// GTO の表は「pairs + known が奇数なら 1」の欄が多い。これを例外なしにした単純な規則。
// 人間向けには「場のペア数と、覚えている枚数（めくった1枚目も含む）の和が奇数なら既知をめくる」。
var checkerTable = makeCheckerTable()

func makeCheckerTable() (table [totalPair + 1][totalPair + 1]uint8) {
	for n := 1; n <= totalPair; n++ {
		for k := 2; k <= n; k++ { // known = 0, 1 と known > pairs は使われない
			if (n+k)%2 == 1 {
				table[n][k] = 1
			}
		}
	}
	return table
}

func chooseKnownChecker(_ *rand.Rand, total, known int) bool {
	pairs := total / 2
	if pairs < 1 || pairs > totalPair || known < 0 || known > totalPair {
		panic(fmt.Sprintf("checkerTable の範囲外です: total=%d, known=%d", total, known))
	}
	return checkerTable[pairs][known] == 1
}

// ===== パス =====

// 既知があと1枚で全ペア分になる局面（期待値が大きくマイナス）で、ペア数 5 以上ならパスする
func passWhenOneShort(pairs, known int) bool {
	return pairs-known == 1 && pairs >= 5
}

// 2つの表で値が違う欄の数と、比べた欄の数（使われる欄 2 ≤ known ≤ pairs だけを数える）
func countDiff(a, b [totalPair + 1][totalPair + 1]uint8) (diff, cells int) {
	for n := 1; n <= totalPair; n++ {
		for k := 2; k <= n; k++ {
			cells++
			if a[n][k] != b[n][k] {
				diff++
			}
		}
	}
	return diff, cells
}

// ===== 表の表示 =====

// 表と、その説明を表示する。which は "optimal", "exploit", "checker" のどれか。
func printTable(which string) error {
	var table [totalPair + 1][totalPair + 1]uint8
	var summary string
	switch which {
	case "optimal":
		table = optimalTable
		summary = fmt.Sprintf("初期局面 (13ペア, 既知0枚) の期待値: 先手の取り枚数 − 後手の取り枚数 = %+.4f",
			optimalValue[totalPair][0])
	case "exploit":
		table = exploitTable
		summary = fmt.Sprintf("初期局面 (13ペア, 既知0枚) の期待値: 自分 − strong の取り枚数 = 先手 %+.4f / 後手 %+.4f",
			exploitMine[totalPair][0], exploitTheirs[totalPair][0])
	case "checker":
		table = checkerTable
		diff, cells := countDiff(checkerTable, optimalTable)
		summary = fmt.Sprintf("optimal（GTO）と値が違う欄: %d / %d 欄", diff, cells)
	default:
		return fmt.Errorf("-table には optimal, exploit, checker のどれかを指定してください（指定値: %q）", which)
	}

	fmt.Printf("%sTable[pairs][known]  (0 = 未知をめくる, 1 = 既知をめくる, . = 使われない欄)\n", which)
	fmt.Print("          known:")
	for k := 0; k <= totalPair; k++ {
		fmt.Printf("%3d", k)
	}
	fmt.Println()
	for n := 1; n <= totalPair; n++ {
		fmt.Printf("pairs %2d        ", n)
		for k := 0; k <= totalPair; k++ {
			// known = 1 は既知のカードが1枚目しかなく、選択の余地がない
			if k < 2 || k > n {
				fmt.Print("  .")
				continue
			}
			fmt.Printf("%3d", table[n][k])
		}
		fmt.Println()
	}
	fmt.Println()
	fmt.Println(summary)
	return nil
}

type card struct {
	rank  int
	suit  string
	owner int // 0=場にある, 1/2=取ったプレイヤー
}

func (c card) String() string {
	labels := map[int]string{1: "A", 11: "J", 12: "Q", 13: "K"}
	label, ok := labels[c.rank]
	if !ok {
		label = fmt.Sprint(c.rank)
	}
	return label + c.suit
}

// com は1人分の COM。覚えているカードを、覚えた順に持つ。
type com struct {
	logic  logic
	memory []int
	rate   float64
}

type game struct {
	rng   *rand.Rand
	cards []card
	open  []int    // 今めくっているカード（最大2枚）
	piles [2][]int // プレイヤーごとに取ったカード
	turn  int      // 0=プレイヤー1, 1=プレイヤー2
	// 続けてパスした回数。passLossStreak 回目にパスした方の負け
	passStreak int
	passLoser  int // パスで負けたプレイヤー（-1 = なし）
	coms       [2]*com
	log        func(format string, args ...any)
}

// first は先手のプレイヤー（0=P1, 1=P2）
func newGame(rng *rand.Rand, players [2]logic, first int, log func(string, ...any)) *game {
	cards := make([]card, 0, rankCount*len(suits))
	for rank := 1; rank <= rankCount; rank++ {
		for _, suit := range suits {
			cards = append(cards, card{rank: rank, suit: suit})
		}
	}
	rng.Shuffle(len(cards), func(i, j int) { cards[i], cards[j] = cards[j], cards[i] })

	return &game{
		rng:       rng,
		cards:     cards,
		turn:      first,
		passLoser: -1,
		coms: [2]*com{
			{logic: players[0], rate: comMemoryRate},
			{logic: players[1], rate: comMemoryRate},
		},
		log: log,
	}
}

// ===== 盤面の参照 =====

func (g *game) isOpen(index int) bool {
	for _, i := range g.open {
		if i == index {
			return true
		}
	}
	return false
}

// 場に残っていて、まだめくられていないカード
func (g *game) remainingCards() []int {
	var result []int
	for i, c := range g.cards {
		if c.owner == 0 && !g.isOpen(i) {
			result = append(result, i)
		}
	}
	return result
}

// 場に残っているカードの枚数（めくっているカードも含む）
func (g *game) fieldCount() int {
	count := 0
	for _, c := range g.cards {
		if c.owner == 0 {
			count++
		}
	}
	return count
}

func (g *game) randomOf(indices []int) int {
	if len(indices) == 0 {
		panic("めくれるカードがありません")
	}
	return indices[g.rng.IntN(len(indices))]
}

// ===== COM =====

func (c *com) remembers(index int) bool {
	for _, i := range c.memory {
		if i == index {
			return true
		}
	}
	return false
}

// めくられたカードを、強さに応じた確率で覚える（どちらがめくったカードでも）
func (c *com) see(g *game, index int) {
	if c.remembers(index) {
		return
	}
	if g.rng.Float64() < c.rate {
		c.memory = append(c.memory, index)
	}
}

// 覚えているカードの中から、指定したカードの相方を探す
func (c *com) knownPartnerOf(g *game, index int) (int, bool) {
	for _, i := range c.memory {
		if i != index && g.cards[i].owner == 0 && g.cards[i].rank == g.cards[index].rank {
			return i, true
		}
	}
	return 0, false
}

// COM が覚えていない残りのカード（なければ残り全部）
func (c *com) unknownCards(g *game) []int {
	remaining := g.remainingCards()
	var unknown []int
	for _, i := range remaining {
		if !c.remembers(i) {
			unknown = append(unknown, i)
		}
	}
	if len(unknown) > 0 {
		return unknown
	}
	return remaining
}

// COM が覚えている残りのカード（めくっているカードは除く）
func (c *com) knownCards(g *game) []int {
	var known []int
	for _, i := range g.remainingCards() {
		if c.remembers(i) {
			known = append(known, i)
		}
	}
	return known
}

// 場に残っているカードのうち、COM が覚えている枚数（めくっているカードも含む）
func (c *com) knownCount(g *game) int {
	count := 0
	for _, i := range c.memory {
		if g.cards[i].owner == 0 {
			count++
		}
	}
	return count
}

func (c *com) firstPick(g *game) int {
	// 覚えている中にペアがあれば、その片方
	for _, i := range c.memory {
		if g.cards[i].owner != 0 {
			continue
		}
		if _, ok := c.knownPartnerOf(g, i); ok {
			return i
		}
	}
	return g.randomOf(c.unknownCards(g))
}

func (c *com) secondPick(g *game, first int) int {
	if partner, ok := c.knownPartnerOf(g, first); ok {
		return partner
	}
	// 相方を知らない: 既知と未知のどちらをめくるかはロジックが決める
	if c.logic.chooseKnown(g.rng, g.fieldCount(), c.knownCount(g)) {
		if known := c.knownCards(g); len(known) > 0 {
			return g.randomOf(known)
		}
	}
	return g.randomOf(c.unknownCards(g))
}

// ===== ゲーム進行 =====

func (g *game) flip(index int) {
	g.open = append(g.open, index)
	for _, c := range g.coms {
		c.see(g, index)
	}
}

func (g *game) finished() bool {
	return g.passLoser >= 0 || len(g.piles[0])+len(g.piles[1]) == totalPair*2
}

// パスするなら、めくる既知のカード2枚を返す
func (c *com) passPicks(g *game) (first, second int, ok bool) {
	if c.logic.shouldPass == nil || g.passStreak >= passLossStreak-1 || c.hasKnownPair(g) {
		return 0, 0, false
	}
	known := c.knownCards(g)
	if len(known) < 2 || !c.logic.shouldPass(g.fieldCount()/2, len(known)) {
		return 0, 0, false
	}
	i := g.rng.IntN(len(known))
	j := g.rng.IntN(len(known) - 1)
	if j >= i {
		j++
	}
	return known[i], known[j], true
}

// 覚えている中に、場に残っているペアがあるか
func (c *com) hasKnownPair(g *game) bool {
	for _, i := range c.memory {
		if g.cards[i].owner != 0 {
			continue
		}
		if _, ok := c.knownPartnerOf(g, i); ok {
			return true
		}
	}
	return false
}

// 1手（2枚めくる）を進める
func (g *game) playTurn() {
	c := g.coms[g.turn]
	first, second, passing := c.passPicks(g)
	if passing {
		g.passStreak++
		g.log("P%d: パス（%d回連続）\n", g.turn+1, g.passStreak)
		g.flip(first)
		g.flip(second)
		if g.passStreak >= passLossStreak {
			g.passLoser = g.turn
			g.open = nil
			return
		}
	} else {
		g.passStreak = 0
		first = c.firstPick(g)
		g.flip(first)
		second = c.secondPick(g, first)
		g.flip(second)
	}

	a, b := g.cards[first], g.cards[second]
	g.open = nil
	if a.rank == b.rank {
		g.cards[first].owner = g.turn + 1
		g.cards[second].owner = g.turn + 1
		g.piles[g.turn] = append(g.piles[g.turn], first, second)
		g.log("P%d: %-3s %-3s ペア！ (%d枚)\n", g.turn+1, a, b, len(g.piles[g.turn]))
		return // そろえたら続けてめくる
	}
	g.log("P%d: %-3s %-3s はずれ\n", g.turn+1, a, b)
	g.turn = 1 - g.turn
}

// パスがこの回数続いたら、この回数目にパスした方の負け
const passLossStreak = 3

// 1ゲームの手数の上限。パス同士で局面が進まなくなったときに止めるため
const maxTurns = 10000

// 1ゲーム遊び、両者の取得枚数と手数、パスで負けたプレイヤー（-1 = なし）を返す
func (g *game) play() (p1, p2, turns, passLoser int, err error) {
	for !g.finished() {
		if turns >= maxTurns {
			return 0, 0, turns, -1, fmt.Errorf("%d手で終わりませんでした（両者がパスを続けている可能性があります）", maxTurns)
		}
		g.playTurn()
		turns++
	}
	return len(g.piles[0]), len(g.piles[1]), turns, g.passLoser, nil
}

func main() {
	games := flag.Int("n", 1, "対戦するゲーム数")
	quiet := flag.Bool("q", false, "各手順を表示せず、集計だけ表示する")
	seed := flag.Uint64("seed", 0, "乱数のシード（0 ならランダム）")
	p1Name := flag.String("p1", "select", "P1 のロジック（"+logicNames()+"）")
	p2Name := flag.String("p2", "strong", "P2 のロジック（"+logicNames()+"）")
	showTable := flag.String("table", "", "DP で求めた表を表示して終了する（optimal / exploit）")
	flag.Parse()

	if *showTable != "" {
		if err := printTable(*showTable); err != nil {
			fmt.Fprintln(os.Stderr, "エラー:", err)
			os.Exit(2)
		}
		return
	}

	var players [2]logic
	for i, name := range []string{*p1Name, *p2Name} {
		l, ok := logics[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "エラー: P%d のロジック %q はありません（%s から選んでください）\n", i+1, name, logicNames())
			os.Exit(2)
		}
		players[i] = l
	}

	if *games < 1 {
		fmt.Fprintln(os.Stderr, "エラー: -n には 1 以上を指定してください")
		os.Exit(2)
	}

	s := *seed
	if s == 0 {
		s = rand.Uint64()
	}
	rng := rand.New(rand.NewPCG(s, s))

	log := func(format string, args ...any) { fmt.Printf(format, args...) }
	if *quiet {
		log = func(string, ...any) {}
	}

	var wins [2]int
	firstWins := 0
	marginSum, firstMarginSum := 0, 0 // P1−P2, 先手−後手 の枚数差の合計
	totalTurns := 0
	passLosses := 0 // パス3回で決着したゲーム数
	for i := 1; i <= *games; i++ {
		first := (i - 1) % 2 // 先手は P1, P2 の交互
		if !*quiet {
			fmt.Printf("===== ゲーム %d（先手 P%d） =====\n", i, first+1)
		}
		p1, p2, turns, passLoser, err := newGame(rng, players, first, log).play()
		if err != nil {
			fmt.Fprintf(os.Stderr, "エラー: ゲーム %d: %v\n", i, err)
			os.Exit(1)
		}
		totalTurns += turns
		winner := 1 // 13ペアは奇数なので引き分けはない
		if passLoser >= 0 {
			winner = 1 - passLoser
			passLosses++
		} else if p1 > p2 {
			winner = 0
		}
		wins[winner]++
		marginSum += p1 - p2
		if first == 0 {
			firstMarginSum += p1 - p2
		} else {
			firstMarginSum += p2 - p1
		}
		if winner == first {
			firstWins++
		}
		if !*quiet {
			if passLoser >= 0 {
				fmt.Printf("結果: パスが%d回続いたため P%d の負け（%d手）\n\n", passLossStreak, passLoser+1, turns)
			} else {
				fmt.Printf("結果: P1 %d枚 対 P2 %d枚（%d手）\n\n", p1, p2, turns)
			}
		}
	}

	fmt.Println(strings.Repeat("=", 30))
	fmt.Printf("シード     : %d\n", s)
	fmt.Printf("P1         : %s (%s)\n", *p1Name, players[0].name)
	fmt.Printf("P2         : %s (%s)\n", *p2Name, players[1].name)
	fmt.Printf("ゲーム数   : %d\n", *games)
	fmt.Printf("P1 の勝ち  : %d (%.1f%%)\n", wins[0], float64(wins[0])/float64(*games)*100)
	fmt.Printf("P2 の勝ち  : %d (%.1f%%)\n", wins[1], float64(wins[1])/float64(*games)*100)
	fmt.Printf("先手の勝ち : %d (%.1f%%)\n", firstWins, float64(firstWins)/float64(*games)*100)
	fmt.Printf("平均枚数差 : P1−P2 %+.3f / 先手−後手 %+.3f\n",
		float64(marginSum)/float64(*games), float64(firstMarginSum)/float64(*games))
	fmt.Printf("平均手数   : %.1f\n", float64(totalTurns)/float64(*games))
	fmt.Printf("パス負け   : %d\n", passLosses)
}

// -p1, -p2 に指定できるロジック名の一覧
func logicNames() string {
	names := make([]string, 0, len(logics))
	for name := range logics {
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
