package bus

import "github.com/redis/go-redis/v9"

// testConnect is Connect for a test that also writes on the broker beside the bus:
// the client itself. OnRedis gives it to Open.
func testConnect(host string) (*redis.Client, error) {
	c, err := Connect(host)
	if err != nil {
		return nil, err
	}
	return c.r, nil
}
