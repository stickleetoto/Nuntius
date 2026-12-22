module nuntius/bench/storage

go 1.24

require (
	go.etcd.io/bbolt v1.4.0
	modernc.org/sqlite v1.37.0
	nuntius v0.0.0
)

replace nuntius => ../..
