//go:build !nomysql

package main

// MySQL ドライバの登録。`-tags nomysql` を付けるとドライバ無しでビルドでき、
// DB を使わないメモリモードでの開発・テストに使える。
import _ "github.com/go-sql-driver/mysql"
