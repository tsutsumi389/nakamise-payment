# nakamise-payment

与信、売上の確定、返金、出店者への送金と、決済代行会社とのやり取りを扱います。カード番号は受け取りません。

- 使えるのは order だけです。決済と返金の閲覧は、運営の役割 `support`、`accountant`、`admin` もできます。`ListMovements` は accounting だけが使えます。
- 与信は1つの注文に1回、売上の確定は全額を1回で行います。
- 結果が分からない決済は、失敗と決めつけずに `PROCESSING` として残し、代行会社に照会します。
- order の `SellerOrderCanceled` を受けると、その店舗の分だけを返金します。返品では `ReturnCompleted` を受けて、決まった額を返金します。同じ取消や返品で2回返金しません。
- 返金の結果が分からないときは、間隔を空けてやり直します。
- 出店者への送金は、settlement の `PayoutRequested` を受けて、決まった額をそのまま送ります。計算はしません。同じ依頼で2回送金しません。
- 店舗の銀行口座は持ちません。本番では、代行会社に登録した店舗の口座へ送ります。
- 送金が済むと `PayoutSucceeded`、断られると `PayoutFailed` を出します。
- `ListMovements` は、動いたお金を代行会社の記録と突き合わせて返します。accounting が差額を見つけるのに使います。
- 返金が済むと `PaymentRefunded`、断られると `RefundFailed` を出します。

## 決済代行会社

本番の代行会社は決まっていません。いまは、お金の動かないテスト用の代行 `testpay`（`cmd/testpay`）につなぎます。
代行会社を決めたら、`internal/adapter` に接続部品を1つ加えます。決済と返金のルールは変わりません。

| トークン | 動き |
| --- | --- |
| `test_ok` | すぐに与信が通る |
| `test_3ds` | 本人認証の画面を通ると、与信が通る |
| `test_declined` | カード会社に断られる |
| `test_no_response` | 与信は通るが、応答が返らない |
| `test_capture_declined` | 与信は通るが、売上の確定を断られる |
| `test_refund_declined` | 売上は確定するが、返金を断られる |

出店者への送金は、100円に満たないと断ります。

## 開発

```sh
export TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres
make check     # 形式、静的検査、テスト
make generate  # db/ を変えたあと
```

## 起動に必要な環境変数

`DATABASE_URL`、`NATS_URL`、`AUTH_ISSUER`、`AUTH_JWKS_URL`、`AUTH_AUDIENCE`、`TESTPAY_URL`。`PORT` の既定は 8080 です。
`testpay` には `PUBLIC_URL`（お客さまのブラウザーから見たURL）が必要です。`STATE_FILE` を入れると、止めても記録が残ります。
手元での起動は [nakamise-platform](https://github.com/tsutsumi389/nakamise-platform) を使います。

## 決まり

- 代行会社に依頼する前に、依頼の内容をDBに保存します。
- 他のサービスのDBは読みません。APIかイベントを使います。
- `db/migrations` の適用済みのファイルは変えず、新しい番号で足します。
