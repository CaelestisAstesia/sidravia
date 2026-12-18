// Package driver implements the experimental Dr.COM login, heartbeat and logout exchanges.
// Each run owns its UDP socket, challenge sequence, session information and module state.
// Packet builders take the configured fields and current session inputs explicitly.
package driver
