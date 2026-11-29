// デモ用のデータ（架空の人・商品）。ここを書き換えて seed.mjs を流し直せば、デモの内容を変えられる。
//
// 決まり:
// - ユーザーの firebase_uid は "demo:<key>"。ログインはできない（出品者・購入者の役）。seed.mjs --clean はこの印で消す
// - 商品の prompt は画像生成（Gemini）への指示。英語で、文字・ロゴ・人の顔を入れない
// - ageH は「何時間前に出品したか」。さがすの新着順が自然になるようにばらす
// - 価格は円。¥300（最低価格）のスマートウォッチは、独自モデルの「相場よりとても安い」注意を出すための商品

export const CATEGORY = {
  books: "01JD0000000000000000000001",
  toys: "01JD0000000000000000000002",
  electronics: "01JD0000000000000000000003",
  handmade: "01JD0000000000000000000004",
  interior: "01JD0000000000000000000005",
  fashion: "01JD0000000000000000000006",
  games: "01JD0000000000000000000007",
  other: "01JD0000000000000000000008",
  sports: "01JD0000000000000000000009",
  beauty: "01JD000000000000000000000A",
  kids: "01JD000000000000000000000B",
};

export const users = [
  { key: "haruka", nickname: "はるか", bio: "服とコスメが好きです。着なくなった服を中心に出品しています。平日は夜に発送します。" },
  { key: "takumi", nickname: "たくみ", bio: "ガジェット好き。買い替えたものを出品しています。動作確認済みのものだけ出します。" },
  { key: "yui", nickname: "ゆい", bio: "本と文房具が好きな大学生です。読み終えた本を中心に出品中。" },
  { key: "kenta", nickname: "けんた", bio: "週末はキャンプと登山。使わなくなった道具を出品しています。" },
  { key: "misaki", nickname: "みさき", bio: "2歳の子どもがいます。サイズアウトしたベビー・キッズ用品を出品しています。" },
  { key: "sota", nickname: "そうた", bio: "ゲームとプラモデルが趣味です。箱・説明書はなるべく残しています。" },
  { key: "ayane", nickname: "あやね", bio: "ハンドメイド作家です。アクセサリーと布小物を作っています。オーダーも相談ください。" },
  { key: "koji", nickname: "こうじ", bio: "引っ越しに向けて家具・家電を整理中です。大きいものは着払いでお願いしています。" },
  { key: "otoku", nickname: "おトク商店", bio: "新品を格安で出品中！即購入OK。" },
];

const P = (s) => `${s}, product photo for a second-hand marketplace listing, shot with a smartphone, soft natural window light, plain light background, centered, no text, no logo, no brand names, no famous product designs, no people`;

export const items = [
  // ---- ファッション ----
  { key: "f1", seller: "haruka", category: "fashion", ageH: 3, title: "ベージュのトレンチコート Mサイズ", price: 4800, condition: "like_new", payer: "seller", method: "anonymous",
    description: "昨年の秋に購入し、数回だけ着用しました。目立つ汚れや傷はありません。\n\nサイズ: M（着丈約100cm、身幅約52cm）\n素材: 綿100%\n\n自宅保管のため、細かいことが気になる方はご遠慮ください。",
    prompt: P("a beige trench coat on a wooden hanger against a white wall") },
  { key: "f2", seller: "haruka", category: "fashion", ageH: 20, title: "白のレザースニーカー 24cm", price: 3200, condition: "good", payer: "seller", method: "courier",
    description: "白のレザースニーカーです。半年ほど履きました。つま先に少しシワがありますが、汚れは落としてあります。\n\nサイズ: 24cm\n箱はありません。",
    prompt: P("a pair of clean white leather low-top sneakers on a light floor") },
  { key: "f3", seller: "haruka", category: "fashion", ageH: 50, title: "ニットのカーディガン グレー", price: 1800, condition: "good", payer: "seller", method: "post",
    description: "グレーのニットカーディガンです。毛玉取りをしてあります。\n\nサイズ: フリー（肩幅約44cm）\n素材: アクリル70%、ウール30%",
    prompt: P("a folded grey knit cardigan on a white bed sheet") },
  { key: "f4", seller: "haruka", category: "fashion", ageH: 120, title: "キャンバス地のトートバッグ", price: 1500, condition: "like_new", payer: "seller", method: "anonymous",
    description: "A4 が入る大きさのトートバッグです。内ポケット1つ。数回使用しました。\n\nサイズ: 縦36cm × 横40cm × マチ12cm",
    prompt: P("a natural canvas tote bag standing upright on a table") },

  // ---- 家電・スマホ・カメラ ----
  { key: "e1", seller: "takumi", category: "electronics", ageH: 1, title: "ミラーレス一眼カメラ ズームレンズ付き", price: 42000, condition: "good", payer: "seller", method: "courier",
    description: "買い替えのため出品します。ミラーレス一眼のボディと標準ズームレンズのセットです。\n\nシャッター回数は約8,000回。外装に小さなスレがありますが、撮影に影響はありません。\n\n付属品: バッテリー、充電器、ストラップ、元箱\nセンサーにゴミの写り込みはありません。",
    prompt: P("a black mirrorless camera with a zoom lens attached, battery and charger beside it, on a wooden desk") },
  { key: "e2", seller: "takumi", category: "electronics", ageH: 8, title: "ワイヤレスイヤホン ノイズキャンセリング", price: 6500, condition: "like_new", payer: "seller", method: "anonymous",
    description: "ノイズキャンセリング付きのワイヤレスイヤホンです。3か月使用しました。\n\nバッテリーの持ちは購入時と変わりません。イヤーピースは新品に交換済みです。\n付属品: 充電ケース、USB-C ケーブル、イヤーピース（S/M/L）",
    prompt: P("a pair of round black wireless earbuds without stems next to an open round black pebble-shaped charging case, unbranded, on a white desk") },
  { key: "e3", seller: "takumi", category: "electronics", ageH: 30, title: "モバイルバッテリー 10000mAh", price: 1800, condition: "good", payer: "seller", method: "post",
    description: "10000mAh のモバイルバッテリーです。USB-C で入出力できます。\n\nスマホを約2回充電できます。本体に小傷があります。",
    prompt: P("a slim black power bank with a USB-C cable on a desk") },
  { key: "e4", seller: "koji", category: "electronics", ageH: 70, title: "電気ケトル 1.0L", price: 1500, condition: "good", payer: "buyer", method: "courier",
    description: "引っ越しのため出品します。1.0L の電気ケトルです。\n\n空だき防止機能付き。内側の水あかは掃除してあります。\n送料は着払いでお願いします。",
    prompt: P("a white electric kettle on a kitchen counter") },
  { key: "e5", seller: "otoku", category: "electronics", ageH: 2, title: "スマートウォッチ 最新モデル 新品未開封", price: 300, condition: "new", payer: "seller", method: "post",
    description: "最新モデルのスマートウォッチ、新品未開封です！\n\n在庫限りの特価です。即購入OK。\n詳しいことはメッセージでお問い合わせください。",
    prompt: P("a smartwatch with a round black face and a silver rim and a black silicone strap, screen off, still in a plain white box, unbranded") },

  // ---- 本・雑誌・漫画 ----
  { key: "b1", seller: "yui", category: "books", ageH: 5, title: "線形代数の教科書（大学1年向け）", price: 1200, condition: "good", payer: "seller", method: "post",
    description: "大学1年の線形代数の授業で使った教科書です。\n\n鉛筆の書き込みが数ページあります（消しゴムで消してあります）。表紙に少し折れがあります。",
    prompt: P("a thick university mathematics textbook with a plain cover, closed, on a desk") },
  { key: "b2", seller: "yui", category: "books", ageH: 26, title: "文庫本 ミステリー小説 5冊セット", price: 1500, condition: "good", payer: "seller", method: "post",
    description: "ミステリー小説の文庫本5冊セットです。どれも1回読んだだけです。\n\n日焼けが少しあります。まとめての出品のため、バラ売りはしていません。",
    prompt: P("a stack of five Japanese paperback books with plain covers") },
  { key: "b3", seller: "yui", category: "books", ageH: 80, title: "料理のレシピ本 毎日のおかず", price: 800, condition: "like_new", payer: "seller", method: "post",
    description: "毎日のおかずのレシピ本です。数回見ただけなので、きれいな状態です。",
    prompt: P("an open cookbook showing photos of home-cooked dishes, on a kitchen table") },
  { key: "b4", seller: "sota", category: "books", ageH: 140, title: "少年漫画 全12巻セット", price: 3600, condition: "good", payer: "buyer", method: "courier",
    description: "完結済みの少年漫画、全12巻セットです。\n\n帯はありません。カバーに軽いスレがあります。\n冊数が多いため、送料は着払いでお願いします。",
    prompt: P("a row of twelve manga volumes with plain spines lined up on a shelf") },

  // ---- おもちゃ・ホビー・グッズ ----
  { key: "t1", seller: "sota", category: "toys", ageH: 12, title: "ロボットのプラモデル 未組立", price: 2800, condition: "new", payer: "seller", method: "courier",
    description: "ロボットのプラモデル、未組立です。中袋も未開封です。\n\n箱に少し潰れがあります。",
    prompt: P("an opened cardboard box with sealed bags of grey plastic model parts on runners, the box lid shows a simple boxy yellow-and-white construction-robot toy drawn as a cute cartoon, unbranded") },
  { key: "t2", seller: "sota", category: "toys", ageH: 45, title: "ボードゲーム 2〜4人用", price: 2500, condition: "good", payer: "seller", method: "courier",
    description: "2〜4人で遊べるボードゲームです。数回遊びました。\n\nコマ・カードの欠品はありません（数えて確認済み）。説明書付き。",
    prompt: P("a board game with colorful wooden pieces and cards laid out on a table") },
  { key: "t3", seller: "misaki", category: "toys", ageH: 95, title: "木のつみき 50ピース", price: 1800, condition: "good", payer: "seller", method: "courier",
    description: "木のつみき50ピースです。子どもが遊んでいたため、角に少し傷があります。\n\n除菌シートで拭いてあります。収納袋付き。",
    prompt: P("colorful wooden toy building blocks scattered on a light wooden floor") },

  // ---- 音楽・ゲーム・映像 ----
  { key: "g1", seller: "sota", category: "games", ageH: 4, title: "携帯ゲーム機 本体 ケース付き", price: 18000, condition: "good", payer: "seller", method: "courier",
    description: "携帯ゲーム機の本体です。動作確認済み。画面に保護フィルムを貼っていたので傷はありません。\n\n付属品: 充電器、ケース\nソフトは付いていません。",
    prompt: P("a generic handheld game console with a dark screen next to a grey carrying case") },
  { key: "g2", seller: "takumi", category: "games", ageH: 60, title: "アコースティックギター 初心者向け", price: 9800, condition: "fair", payer: "buyer", method: "courier",
    description: "初心者向けのアコースティックギターです。弦は先月張り替えました。\n\nボディに打痕が2か所あります（写真参照）。ソフトケース付き。\n大きいので送料は着払いでお願いします。",
    prompt: P("an acoustic guitar leaning against a white wall with a black soft case") },
  { key: "g3", seller: "haruka", category: "games", ageH: 200, title: "レコード ジャズ名盤 3枚", price: 2400, condition: "good", payer: "seller", method: "post",
    description: "ジャズのレコード3枚です。再生確認済み。ジャケットに少しスレがあります。",
    prompt: P("three vinyl records in plain sleeves fanned out on a table") },

  // ---- インテリア・住まい・小物 ----
  { key: "i1", seller: "koji", category: "interior", ageH: 6, title: "木製のローテーブル 幅90cm", price: 5500, condition: "good", payer: "buyer", method: "courier",
    description: "引っ越しのため出品します。木製のローテーブルです。\n\nサイズ: 幅90cm × 奥行45cm × 高さ38cm\n天板に小さな傷があります。脚は取り外せます。\n大型のため送料は着払いでお願いします。",
    prompt: P("a low wooden coffee table in a bright living room") },
  { key: "i2", seller: "koji", category: "interior", ageH: 40, title: "デスクライト LED 調光付き", price: 2200, condition: "like_new", payer: "seller", method: "courier",
    description: "LED のデスクライトです。明るさを5段階で変えられます。半年使用しました。",
    prompt: P("a minimalist white LED desk lamp on a wooden desk") },
  { key: "i3", seller: "ayane", category: "interior", ageH: 75, title: "観葉植物の鉢カバー 陶器", price: 1600, condition: "new", payer: "seller", method: "courier",
    description: "陶器の鉢カバーです。直径15cm の鉢が入ります。\n\n未使用ですが、自宅保管品です。",
    prompt: P("a white ceramic plant pot cover with a small green plant inside") },
  { key: "i4", seller: "koji", category: "interior", ageH: 160, title: "収納ボックス 布製 3個セット", price: 1200, condition: "good", payer: "seller", method: "post",
    description: "折りたためる布製の収納ボックス3個セットです。\n\nサイズ: 各 幅38cm × 奥行26cm × 高さ25cm",
    prompt: P("three grey fabric storage boxes stacked on a shelf") },

  // ---- ハンドメイド ----
  { key: "h1", seller: "ayane", category: "handmade", ageH: 9, title: "ハンドメイド ピアス 淡水パール", price: 1400, condition: "new", payer: "seller", method: "post",
    description: "淡水パールのピアスです。金具はサージカルステンレスなので、金属アレルギーの方にも使いやすいです。\n\nイヤリングへの変更もできます（購入前にコメントください）。",
    prompt: P("a pair of handmade freshwater pearl earrings on a small white dish") },
  { key: "h2", seller: "ayane", category: "handmade", ageH: 55, title: "刺繍のミニポーチ 花柄", price: 1100, condition: "new", payer: "seller", method: "post",
    description: "花の刺繍をしたミニポーチです。リップやイヤホンを入れるのにちょうどよい大きさです。\n\nサイズ: 縦10cm × 横14cm",
    prompt: P("a small handmade linen pouch with flower embroidery on a table") },
  { key: "h3", seller: "ayane", category: "handmade", ageH: 110, title: "手編みのマフラー ネイビー", price: 2600, condition: "new", payer: "seller", method: "post",
    description: "毛糸で編んだマフラーです。長さ約160cm。\n\n手洗いできます。",
    prompt: P("a hand-knitted navy blue scarf neatly folded") },

  // ---- スポーツ・レジャー ----
  { key: "s1", seller: "kenta", category: "sports", ageH: 7, title: "キャンプ用の折りたたみチェア", price: 2800, condition: "good", payer: "seller", method: "courier",
    description: "キャンプ用の折りたたみチェアです。10回ほど使いました。\n\n耐荷重100kg。収納袋付き。座面に少し色あせがあります。",
    prompt: P("a folding camping chair set up on grass outdoors") },
  { key: "s2", seller: "kenta", category: "sports", ageH: 35, title: "登山用ザック 30L", price: 6800, condition: "good", payer: "seller", method: "courier",
    description: "日帰り登山用の30L ザックです。レインカバー付き。\n\n背面のメッシュに少し汚れがありますが、洗ってあります。",
    prompt: P("a 30 liter hiking backpack standing upright on a wooden floor") },
  { key: "s3", seller: "kenta", category: "sports", ageH: 85, title: "ヨガマット 厚さ6mm", price: 1300, condition: "like_new", payer: "seller", method: "courier",
    description: "厚さ6mm のヨガマットです。数回使用しました。収納ベルト付き。",
    prompt: P("a rolled purple yoga mat with a strap on a wooden floor") },
  { key: "s4", seller: "kenta", category: "sports", ageH: 180, title: "テニスラケット 2本セット", price: 3500, condition: "fair", payer: "seller", method: "courier",
    description: "テニスラケット2本セットです。グリップは巻き直してあります。\n\nフレームに擦り傷があります。ガットは張ってあります。",
    prompt: P("two plain unbranded tennis rackets with solid dark grey frames and plain white strings with no stencil, crossed on a light background") },

  // ---- コスメ・香水・美容 ----
  { key: "c1", seller: "haruka", category: "beauty", ageH: 15, title: "アイシャドウパレット 9色", price: 1900, condition: "like_new", payer: "seller", method: "anonymous",
    description: "9色のアイシャドウパレットです。2回だけ使用しました。\n\nブラシは未使用です。使用期限は2027年です。",
    prompt: P("an open eyeshadow palette with nine neutral shades, plain packaging") },
  { key: "c2", seller: "haruka", category: "beauty", ageH: 90, title: "ヘアドライヤー 大風量", price: 3800, condition: "good", payer: "seller", method: "courier",
    description: "大風量のヘアドライヤーです。1年使用しました。温風・冷風の切り替えができます。\n\nフィルターは掃除済みです。",
    prompt: P("a white hair dryer with its cord neatly coiled on a vanity table") },

  // ---- ベビー・キッズ ----
  { key: "k1", seller: "misaki", category: "kids", ageH: 10, title: "ベビーカー A型 折りたたみ", price: 8500, condition: "good", payer: "buyer", method: "courier",
    description: "生後1か月から使えるA型ベビーカーです。1年半使いました。\n\nタイヤに使用感がありますが、走行に問題はありません。シートは洗ってあります。\n大型のため送料は着払いでお願いします。",
    prompt: P("a folded lightweight baby stroller standing in an entryway") },
  { key: "k2", seller: "misaki", category: "kids", ageH: 48, title: "子ども服 90cm 5点セット", price: 1600, condition: "good", payer: "seller", method: "post",
    description: "90cm の子ども服5点セットです（Tシャツ2枚、ズボン2本、パーカー1枚）。\n\nどれも洗濯済みです。",
    prompt: P("five small toddler clothes neatly laid out flat on a bed") },
  { key: "k3", seller: "misaki", category: "kids", ageH: 130, title: "絵本 10冊セット 0〜3歳", price: 2000, condition: "fair", payer: "seller", method: "courier",
    description: "0〜3歳向けの絵本10冊セットです。\n\n角にかじった跡がある本が2冊あります。読む分には問題ありません。",
    prompt: P("a stack of colorful children's picture books with plain covers") },

  // ---- その他 ----
  { key: "o1", seller: "yui", category: "other", ageH: 18, title: "万年筆と替えインク", price: 2200, condition: "like_new", payer: "seller", method: "post",
    description: "細字の万年筆と替えインク（青・黒）のセットです。数回使って洗浄してあります。",
    prompt: P("an unbranded plain navy fountain pen and a few loose blue ink cartridges without packaging, on a blank notebook page") },
  { key: "o2", seller: "koji", category: "other", ageH: 65, title: "観葉植物 パキラ 中サイズ", price: 1500, condition: "good", payer: "buyer", method: "courier",
    description: "パキラの鉢植えです。高さ約50cm。元気に育っています。\n\n生き物なので、到着後はすぐに箱から出してください。送料は着払いでお願いします。",
    prompt: P("a potted money tree plant about 50 cm tall in a bright room") },

  // ---- 取引中・取引完了（sold / trading）にする商品 ----
  { key: "x1", seller: "takumi", category: "electronics", ageH: 260, title: "キーボード メカニカル 茶軸", price: 5200, condition: "good", payer: "seller", method: "courier",
    description: "メカニカルキーボード（茶軸）です。キーキャップは洗浄済みです。",
    prompt: P("a mechanical keyboard with dark keycaps on a desk") },
  { key: "x2", seller: "haruka", category: "fashion", ageH: 300, title: "デニムジャケット Sサイズ", price: 2900, condition: "good", payer: "seller", method: "anonymous",
    description: "デニムジャケットです。数回着用しました。",
    prompt: P("a light blue denim jacket on a hanger") },
  { key: "x3", seller: "yui", category: "books", ageH: 330, title: "英単語帳 大学受験用", price: 600, condition: "fair", payer: "seller", method: "post",
    description: "大学受験用の英単語帳です。マーカーの書き込みがあります。",
    prompt: P("a worn thick study book with a plain solid green cover and colorful sticky notes on the page edges, cover has no title") },
  { key: "x4", seller: "kenta", category: "sports", ageH: 360, title: "ランニングシューズ 27cm", price: 3800, condition: "good", payer: "seller", method: "courier",
    description: "ランニングシューズです。100km ほど走りました。",
    prompt: P("a pair of running shoes on a light floor") },
  { key: "x5", seller: "ayane", category: "handmade", ageH: 400, title: "レジンのヘアクリップ", price: 900, condition: "new", payer: "seller", method: "post",
    description: "押し花を閉じ込めたレジンのヘアクリップです。",
    prompt: P("a handmade resin hair clip with pressed flowers inside") },
  { key: "x6", seller: "sota", category: "games", ageH: 150, title: "ゲームソフト アクションRPG", price: 3000, condition: "good", payer: "seller", method: "anonymous",
    description: "アクションRPG のゲームソフトです。動作確認済み。",
    prompt: P("a plain dark blue plastic game disc case lying flat on a table, cover is an abstract painted fantasy landscape, completely unbranded, no platform logo, no lettering") },
  { key: "x7", seller: "misaki", category: "kids", ageH: 210, title: "抱っこ紐 新生児から", price: 4500, condition: "good", payer: "seller", method: "courier",
    description: "新生児から使える抱っこ紐です。洗濯済みです。",
    prompt: P("a baby carrier laid flat on a sofa") },
];

// 取引。completed = 取引完了（商品は sold、お互いの取引コメントつき）、paid = 支払い済み（商品は取引中）
export const transactions = [
  { item: "x1", buyer: "sota", status: "completed", payment: "card", ageH: 240,
    reviews: { buyer: "丁寧に梱包していただき、すぐに届きました。ありがとうございました。", seller: "スムーズにお取引できました。また機会があればよろしくお願いします。" } },
  { item: "x2", buyer: "yui", status: "completed", payment: "convenience", ageH: 280,
    reviews: { buyer: "写真どおりきれいな状態でした。大切に着ます。", seller: "受け取りまで早く連絡いただき助かりました。" } },
  { item: "x3", buyer: "misaki", status: "completed", payment: "card", ageH: 310,
    reviews: { buyer: "説明どおりの状態でした。ありがとうございます。", seller: "ありがとうございました！" } },
  { item: "x4", buyer: "takumi", status: "completed", payment: "carrier", ageH: 340,
    reviews: { buyer: "サイズもぴったりでした。", seller: "迅速なお取引ありがとうございました。" } },
  { item: "x5", buyer: "haruka", status: "completed", payment: "card", ageH: 380,
    reviews: { buyer: "とてもかわいいです。また購入させてください。", seller: "気に入っていただけてうれしいです。" } },
  { item: "x6", buyer: "kenta", status: "paid", payment: "card", ageH: 20 },
  { item: "x7", buyer: "haruka", status: "paid", payment: "bank", ageH: 30 },
];

// 商品へのコメント（誰でも読める Q&A）
export const comments = [
  { item: "e1", user: "kenta", ageH: 0.5, body: "レンズにカビや曇りはありますか？" },
  { item: "e1", user: "takumi", ageH: 0.3, body: "カビ・曇りはありません。購入後は防湿庫で保管していました。" },
  { item: "f1", user: "misaki", ageH: 2, body: "肩幅は何cmくらいでしょうか？" },
  { item: "f1", user: "haruka", ageH: 1.5, body: "肩幅は約42cmです。" },
  { item: "k1", user: "haruka", ageH: 6, body: "雨よけのカバーは付いていますか？" },
  { item: "k1", user: "misaki", ageH: 5, body: "付いていません。本体のみです。" },
  { item: "e5", user: "takumi", ageH: 1, body: "この価格は本当ですか？型番を教えてください。" },
  { item: "h1", user: "yui", ageH: 4, body: "イヤリングに変更してから購入したいです。" },
  { item: "h1", user: "ayane", ageH: 3.5, body: "ありがとうございます。変更できますので、購入時のメッセージでお知らせください。" },
];

// いいね: [商品, いいねした人...]
export const likes = [
  ["e1", "kenta", "sota", "yui", "koji"],
  ["e2", "haruka", "yui", "misaki"],
  ["f1", "misaki", "yui", "ayane"],
  ["g1", "takumi", "kenta"],
  ["s1", "koji", "takumi"],
  ["s2", "takumi"],
  ["k1", "haruka"],
  ["h1", "yui", "haruka", "misaki"],
  ["h3", "kenta"],
  ["i1", "yui", "misaki"],
  ["i2", "yui"],
  ["t2", "kenta", "takumi"],
  ["b2", "ayane"],
  ["c1", "ayane", "misaki"],
  ["o1", "haruka"],
];

// フォロー: [フォローする人, フォローされる人...]
export const follows = [
  ["yui", "ayane", "haruka"],
  ["misaki", "haruka", "ayane"],
  ["kenta", "takumi"],
  ["takumi", "sota", "kenta"],
  ["sota", "takumi"],
  ["haruka", "ayane"],
];

// 購入前の相談（DM）。[商品, 相談した人, [送った人, 本文]...]
export const conversations = [
  { item: "e1", buyer: "sota", ageH: 0.8, messages: [
    ["sota", "はじめまして。購入を考えています。38,000円にしていただくことはできますか？"],
    ["takumi", "ご連絡ありがとうございます。40,000円でしたらお受けできます。"],
    ["sota", "ありがとうございます。少し考えさせてください。"],
  ] },
  { item: "s2", buyer: "takumi", ageH: 10, messages: [
    ["takumi", "背面の長さは何cmくらいですか？"],
    ["kenta", "背面長は約48cmです。身長170cm前後の方にちょうどよいと思います。"],
  ] },
];
