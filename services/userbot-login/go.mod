module github.com/mrjvadi/antispamV2/services/userbot-login

go 1.25.0

require (
	github.com/go-faster/errors v0.7.1
	github.com/gotd/td v0.159.0
	github.com/mrjvadi/antispamV2/services/userbot-pool v0.0.0
	github.com/mrjvadi/antispamV2/shared v0.0.0
)

replace (
	github.com/mrjvadi/antispamV2/services/userbot-pool => ../userbot-pool
	github.com/mrjvadi/antispamV2/shared => ../../shared
)
