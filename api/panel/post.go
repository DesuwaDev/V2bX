package panel

// Post sends a compiled-in feature's report (module/) as JSON to path, with the node's credentials
// and headers like every request
func (c *Client) Post(path string, body any) error {
	r, err := c.client.R().
		SetBody(body).
		ForceContentType("application/json").
		Post(path)
	return c.checkResponse(r, path, err)
}
