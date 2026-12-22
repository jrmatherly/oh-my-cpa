package management

// GatewayState is what one console remembers about its gateway. Every management client
// of that console shares it.
type GatewayState struct {
	credentials *credentialCacheStore
}

func NewGatewayState() *GatewayState {
	return &GatewayState{credentials: newCredentialCacheStore()}
}

func (c *Client) WithGatewayState(state *GatewayState) *Client {
	if c != nil && state != nil {
		c.credCache = state.credentials
	}
	return c
}
