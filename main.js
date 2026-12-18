{
// ===== 定数 =====
const SINGLE = 1;                   // ひとり用（あなた vs COM）
const VERSUS = 2;                   // ふたり用
const RANK_COUNT = 13;              // 1〜13
const TOTAL_PAIRS = RANK_COUNT;
const SUITS = ['♥', '♠'];           // 各数字を2枚ずつ
const RANK_LABELS = { 1: 'A', 11: 'J', 12: 'Q', 13: 'K' };
const COM = 1;                      // ひとり用で COM が担当するプレイヤー番号（0 始まり）

// ===== COM の強さ =====
// 2枚目の判断表 TABLE[pairs][known]（sim/main.go の動的計画法で求めたもの）
//   pairs = 場に残っているペア数, known = そのうち中身を覚えている枚数（めくった1枚目も含む）
//   0 = 未知のカードをめくる, 1 = 既知のカードをめくる
// 1枚目の相方を覚えていないときだけ使う。
// GTO: 相手も最善を尽くす前提で、平均枚数差を最大にする表
const GTO_TABLE = [
  //  known:      0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13
  /* pairs  0 */ [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],  // 使わない
  /* pairs  1 */ [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  2 */ [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  3 */ [0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  4 */ [0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  5 */ [0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  6 */ [0, 0, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  7 */ [0, 0, 0, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0],
  /* pairs  8 */ [0, 0, 1, 0, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0],
  /* pairs  9 */ [0, 0, 1, 1, 1, 1, 1, 0, 1, 0, 0, 0, 0, 0],
  /* pairs 10 */ [0, 0, 0, 1, 0, 1, 0, 1, 0, 1, 0, 0, 0, 0],
  /* pairs 11 */ [0, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 0, 0],
  /* pairs 12 */ [0, 0, 0, 1, 0, 1, 1, 1, 0, 1, 0, 1, 0, 0],
  /* pairs 13 */ [0, 0, 1, 0, 1, 0, 1, 1, 1, 0, 1, 0, 1, 0],
];

// memoryRate: めくられたカードを覚える確率
// forgetRate: 覚えていないカードがめくられるたびに、覚えている各カードを忘れる確率
// knownTable: 2枚目の判断表（なければ常に未知のカードをめくる）
// pass: 不利な局面でパス（既知のカードを2枚めくる）する。このレベルが相手のときだけ、
//       パスが PASS_FOUL_STREAK 回続くことになるめくり方は反則として、めくれない
// warning: 選んだときに「とても強いAIです」の確認ダイアログを出し、この文を表示する
const COM_LEVELS = {
  weak:   { memoryRate: 1, forgetRate: 0.2 },
  normal: { memoryRate: 1, forgetRate: 0.1 },
  strong: { memoryRate: 1 },
  gto:    { memoryRate: 1, knownTable: GTO_TABLE, warning: 'ゲーム理論上の最善の戦略です' },
  god:    { memoryRate: 1, knownTable: GTO_TABLE, pass: true, warning: '完全記憶のプレイヤーに対して71%の勝率。同一局面を3回繰り返すと反則負けのルールが適用されます' },
};
const PASS_FOUL_STREAK = 3;
const DEFAULT_LEVEL = 'normal';

const MISS_SHAKE_DELAY = 300;       // 外れたとき揺らし始めるまで (ms)
const MISS_FLIP_BACK_DELAY = 1600;  // 外れたカードを裏に戻すまで (ms)
const COLLECT_DELAY = 700;          // そろったカードを手元に集めるまで (ms)
const COM_FLIP_DELAY = 1000;        // COM が1枚めくるまでの間 (ms)
const RESULT_DELAY = 700;           // 終了後に結果を出すまで (ms)

const el = id => document.getElementById(id);

// ===== 状態 =====
let state;
let locked = false;   // アニメーション中の操作ロック

// ===== ユーティリティ =====
function shuffle(array) {
  for (let i = array.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [array[i], array[j]] = [array[j], array[i]];
  }
  return array;
}

function rankLabel(rank) {
  return RANK_LABELS[rank] || rank;
}

function cardElement(index) {
  return document.querySelector(`[data-index="${index}"]`);
}

// メッセージは手番のプレイヤーの横に出す（右上のプレイヤーは左、左下のプレイヤーは右）
function setMessage(text) {
  for (const player of [0, 1]) {
    el(`message-${player + 1}`).textContent = player === state.turn ? text : '';
  }
}

// 遅延実行。待っている間に新しいゲームが始まっていたら実行しない
function later(fn, ms) {
  const game = state;
  setTimeout(() => {
    if (state === game) fn();
  }, ms);
}

function playerName(player) {
  if (state.mode === SINGLE) return player === COM ? 'COM' : 'あなた';
  return `プレイヤー${player + 1}`;
}

function pairCount(player) {
  return state.piles[player].length / 2;
}

function isComTurn() {
  return state.mode === SINGLE && state.turn === COM;
}

// パスの反則ルールを使うか（パスする COM が相手のときだけ）
function passRuleActive() {
  return state.mode === SINGLE && COM_LEVELS[state.level].pass === true;
}

// ===== ゲーム生成 =====
function createGame(mode, level) {
  const cards = [];
  for (let rank = 1; rank <= RANK_COUNT; rank++) {
    for (const suit of SUITS) {
      cards.push({ rank, suit, owner: 0 }); // owner: 0=場にある, 1/2=取ったプレイヤー
    }
  }
  return {
    mode,
    level,             // COM の強さ（COM_LEVELS のキー）
    comMemory: [],     // COM が覚えているカードのインデックス
    cards: shuffle(cards),
    openIndices: [],   // 今めくっているカード（最大2枚）
    piles: [[], []],   // プレイヤーごとに取ったカード（取った順のインデックス）
    turn: 0,           // 0=プレイヤー1（あなた）, 1=プレイヤー2（COM）
    seenIndices: [],   // 一度でも表になったカード（パスの判定用）
    openWasSeen: [],   // 今めくっているカードが、めくる前から表になったことがあったか
    passStreak: 0,     // 続けてパスした回数
    finished: false,
  };
}

// ===== 描画 =====
function cardFaceHtml(card) {
  const label = rankLabel(card.rank);
  const colorClass = card.suit === '♥' ? 'red' : '';
  return `
        <span class="card-front ${colorClass}">
          <span class="corner top"><span>${label}</span><span>${card.suit}</span></span>
          <span class="number">${label}</span>
          <span class="corner bottom"><span>${label}</span><span>${card.suit}</span></span>
        </span>`;
}

function cardHtml(card, index) {
  // 取られたカードの場所は空けておき、残りのカードの位置をずらさない
  if (card.owner) return '<span class="card empty" aria-hidden="true"></span>';

  const isOpen = state.openIndices.includes(index);
  const ariaLabel = isOpen ? `${rankLabel(card.rank)}（${card.suit}）` : '裏向きのカード';
  return `
    <button class="card ${isOpen ? 'face-up' : ''}" data-index="${index}" aria-label="${ariaLabel}">
      <span class="card-inner">
        <span class="card-back"></span>${cardFaceHtml(card)}
      </span>
    </button>`;
}

function renderGrid() {
  el('grid').innerHTML = state.cards.map(cardHtml).join('');
  el('grid').classList.toggle('com-turn', isComTurn());
}

function renderPlayers() {
  for (const player of [0, 1]) {
    const isTurn = state.turn === player && !state.finished;
    el(`area-${player + 1}`).classList.toggle('active', isTurn);
    el(`info-${player + 1}`).textContent = playerName(player);

    // 取ったカードは裏向きに1つの山にして、枚数だけ表示する
    const count = state.piles[player].length;
    const pile = el(`pile-${player + 1}`);
    pile.setAttribute('aria-label', `取ったカード ${count}枚`);
    pile.innerHTML = count
      ? `<span class="pile-slot"><span class="card-back"></span></span><span class="pile-count">${count}</span>`
      : '<span class="pile-slot"></span>';
  }
}

function render() {
  el('mode-single').setAttribute('aria-pressed', state.mode === SINGLE);
  el('mode-versus').setAttribute('aria-pressed', state.mode === VERSUS);
  el('level-switch').hidden = state.mode !== SINGLE;
  for (const button of el('level-switch').querySelectorAll('button')) {
    button.setAttribute('aria-pressed', button.dataset.level === state.level);
  }
  renderPlayers();
  renderGrid();
}

// ===== ゲーム進行 =====
function onCardClick(index) {
  if (isComTurn()) return;
  if (isFoul(index)) {
    setMessage('そのカードは反則です');
    return;
  }
  flipCard(index);
}

// 2枚目にめくると、パスが PASS_FOUL_STREAK 回続くことになるカードか
// （1枚目も2枚目も前に表になったことがあり、ペアにならない）
function isFoul(index) {
  if (!passRuleActive() || state.passStreak < PASS_FOUL_STREAK - 1) return false;
  if (state.openIndices.length !== 1 || !state.openWasSeen[0]) return false;
  const card = state.cards[index];
  if (card.owner || state.openIndices.includes(index) || !state.seenIndices.includes(index)) return false;
  return card.rank !== state.cards[state.openIndices[0]].rank;
}

function flipCard(index) {
  const card = state.cards[index];
  if (locked || state.finished || card.owner || state.openIndices.includes(index)) return;

  state.openIndices.push(index);
  state.openWasSeen.push(state.seenIndices.includes(index));
  if (!state.seenIndices.includes(index)) state.seenIndices.push(index);
  cardElement(index).classList.add('face-up');
  comSee(index);

  if (state.openIndices.length < 2) {
    setMessage('');
    return;
  }

  const [a, b] = state.openIndices;
  const isPass = state.openWasSeen.every(Boolean);  // 2枚とも前に表になったことがあるカード
  state.openWasSeen = [];
  if (state.cards[a].rank === state.cards[b].rank) {
    state.passStreak = 0;
    onMatch(a, b);
  } else {
    state.passStreak = isPass ? state.passStreak + 1 : 0;
    onMiss(a, b);
  }
}

function onMatch(a, b) {
  locked = true;
  const owner = state.turn + 1;
  for (const i of [a, b]) cardElement(i)?.classList.add('matched');
  setMessage(`${playerName(state.turn)}がペア！${isComTurn() ? '' : 'もう一度どうぞ'}`);

  // 少し見せてから手元に集める
  later(() => {
    state.cards[a].owner = owner;
    state.cards[b].owner = owner;
    state.piles[state.turn].push(a, b);
    state.openIndices = [];
    locked = false;
    render();

    if (pairCount(0) + pairCount(1) === TOTAL_PAIRS) {
      finishGame();
    } else if (isComTurn()) {
      playComTurn();
    }
  }, COLLECT_DELAY);
}

function onMiss(a, b) {
  locked = true;

  later(() => {
    for (const i of [a, b]) cardElement(i)?.classList.add('miss');
  }, MISS_SHAKE_DELAY);

  later(() => {
    state.openIndices = [];
    locked = false;
    state.turn = state.turn === 0 ? 1 : 0;
    setMessage(`${playerName(state.turn)}の番です`);
    render();
    if (isComTurn()) playComTurn();
  }, MISS_FLIP_BACK_DELAY);
}

// ===== COM =====
// めくられたカードを、強さに応じた確率で覚える（どちらがめくったカードでも）
function comSee(index) {
  if (state.mode !== SINGLE || state.comMemory.includes(index)) return;
  const { memoryRate, forgetRate = 0 } = COM_LEVELS[state.level];
  // 忘れる判定は新しいカードを覚える前に行い、直近にめくられたカードは必ず残す
  if (forgetRate > 0) state.comMemory = state.comMemory.filter(() => Math.random() >= forgetRate);
  if (Math.random() < memoryRate) state.comMemory.push(index);
}

function randomOf(indices) {
  return indices[Math.floor(Math.random() * indices.length)];
}

// 場に残っていて、まだめくられていないカード
function remainingCards() {
  return state.cards
    .map((card, index) => index)
    .filter(i => !state.cards[i].owner && !state.openIndices.includes(i));
}

// COM が覚えていない残りのカード（なければ残り全部）
function unknownCards() {
  const remaining = remainingCards();
  const unknown = remaining.filter(i => !state.comMemory.includes(i));
  return unknown.length ? unknown : remaining;
}

// COM が覚えている残りのカード（めくっているカードは除く）
function knownCards() {
  return remainingCards().filter(i => state.comMemory.includes(i));
}

// 覚えているカードの中から、指定したカードの相方を探す
function knownPartnerOf(index) {
  return state.comMemory.find(i =>
    i !== index && !state.cards[i].owner && state.cards[i].rank === state.cards[index].rank);
}

function comFirstPick() {
  // 覚えている中にペアがあれば、その片方
  const knownPair = state.comMemory.find(i => !state.cards[i].owner && knownPartnerOf(i) !== undefined);
  return knownPair ?? randomOf(unknownCards());
}

function comSecondPick(first) {
  const partner = knownPartnerOf(first);
  if (partner !== undefined) return partner;

  // 相方を知らない: 判断表があれば、既知と未知のどちらをめくるか決める
  if (shouldFlipKnown()) {
    const known = knownCards();
    if (known.length) return randomOf(known);
  }
  return randomOf(unknownCards());
}

function shouldFlipKnown() {
  const table = COM_LEVELS[state.level].knownTable;
  if (!table) return false;
  const onField = state.cards.filter(card => !card.owner).length;
  const pairs = onField / 2;
  const known = state.comMemory.filter(i => !state.cards[i].owner).length;
  const value = table[pairs]?.[known];
  if (value === undefined) {
    throw new Error(`判断表の範囲外です: pairs=${pairs}, known=${known}`);
  }
  return value === 1;
}

// パスするなら、めくる既知のカード2枚を返す（しないなら null）
// 「残りペア数 − 既知 = 1」かつ「残りペア数 ≥ 5」の局面でパスする。反則になる回数目のパスはしない
function comPassPicks() {
  if (!COM_LEVELS[state.level].pass || state.passStreak >= PASS_FOUL_STREAK - 1) return null;
  const hasKnownPair = state.comMemory.some(i => !state.cards[i].owner && knownPartnerOf(i) !== undefined);
  if (hasKnownPair) return null;
  const known = knownCards();
  const pairs = state.cards.filter(card => !card.owner).length / 2;
  if (known.length < 2 || pairs - known.length !== 1 || pairs < 5) return null;
  const first = randomOf(known);
  return [first, randomOf(known.filter(i => i !== first))];
}

function playComTurn() {
  later(() => {
    const pass = comPassPicks();
    const first = pass ? pass[0] : comFirstPick();
    flipCard(first);
    later(() => flipCard(pass ? pass[1] : comSecondPick(first)), COM_FLIP_DELAY);
  }, COM_FLIP_DELAY);
}

// ===== 終了 =====
function finishGame() {
  state.finished = true;
  renderPlayers();

  const [p1, p2] = state.piles.map(pile => pile.length);  // 取った枚数
  el('result-title').textContent =
    p1 === p2 ? '引き分け' : `${playerName(p1 > p2 ? 0 : 1)}の勝ち！`;
  el('result-text').textContent = `${p1}枚 対 ${p2}枚`;

  later(() => {
    el('result').classList.add('show');
    el('play-again').focus();
  }, RESULT_DELAY);
}

function startGame(mode = state?.mode ?? SINGLE, level = state?.level ?? DEFAULT_LEVEL) {
  state = createGame(mode, level);
  locked = false;
  el('result').classList.remove('show');
  setMessage(`${playerName(0)}の番です`);
  render();
}

// ===== 強い COM を選んだときの確認ダイアログ =====
let pendingLevel = null;  // 確認待ちの強さ

function selectLevel(button) {
  const level = button.dataset.level;
  const { warning } = COM_LEVELS[level];
  if (!warning) {
    startGame(SINGLE, level);
    return;
  }
  pendingLevel = level;
  el('level-warning-text').textContent = warning;
  el('level-warning').classList.add('show');
  el('level-warning-ok').focus();
}

function closeLevelWarning(accept) {
  el('level-warning').classList.remove('show');
  if (accept && pendingLevel) startGame(SINGLE, pendingLevel);
  pendingLevel = null;
}

// ===== イベント =====
el('grid').addEventListener('click', e => {
  const card = e.target.closest('.card[data-index]');
  if (card) onCardClick(Number(card.dataset.index));
});
el('new-game').onclick = () => startGame();
el('play-again').onclick = () => startGame();
el('mode-single').onclick = () => startGame(SINGLE);
el('mode-versus').onclick = () => startGame(VERSUS);
for (const button of el('level-switch').querySelectorAll('button')) {
  button.onclick = () => selectLevel(button);
}
el('level-warning-ok').onclick = () => closeLevelWarning(true);
el('level-warning-cancel').onclick = () => closeLevelWarning(false);
el('level-warning').addEventListener('click', e => {
  if (e.target === e.currentTarget) closeLevelWarning(false); // 外側をクリック
});
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && pendingLevel) closeLevelWarning(false);
});

// ===== 起動（ホットリロード時は状態を復元） =====
function boot(saved) {
  const isValid = saved?.cards?.length === RANK_COUNT * SUITS.length && Array.isArray(saved.piles);
  if (!isValid) {
    startGame(SINGLE);
    return;
  }
  state = saved;
  if (!(state.level in COM_LEVELS)) state.level = DEFAULT_LEVEL;
  state.comMemory ??= [];
  state.seenIndices ??= [];
  state.passStreak ??= 0;
  state.openIndices = [];
  state.openWasSeen = [];
  locked = false;
  render();
  if (state.finished) finishGame();
  else if (isComTurn()) playComTurn();
}

const hot = window.claude?.hot;
hot?.snapshot?.(() => state);
if (hot?.ready) hot.ready(boot);
else boot(hot?.data);
}
