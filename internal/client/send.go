package client

import "context"

// Send makes one API request with the client's login and decodes the answer
// into out (if not nil). It is for callers such as the MCP server that pass
// requests through by path instead of through a typed method.
func (c *Client) Send(ctx context.Context, method, path string, body, out any) error {
	return c.do(ctx, method, path, body, out)
}
