// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/pat3icki/glint/pkg/blockchain"
)

func (s *Server) routes() {
	v1 := s.engine.Group("/v1")
	v1.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	v1.GET("/flavours", s.listFlavours)
	v1.POST("/flavours/:flavour/call/:method", s.call)
}

func (s *Server) listFlavours(c *gin.Context) {
	type item struct {
		FlavourName string `json:"flavour_name"`
		Name        string `json:"name"`
	}
	all := s.caller.All()
	out := make([]item, 0, len(all))
	for _, p := range all {
		out = append(out, item{FlavourName: p.FlavourName(), Name: p.DisplayName()})
	}
	c.JSON(http.StatusOK, out)
}

// call treats the request body as the params: a JSON array, or an object keyed
// by ABI input name. An empty body is a zero-argument call. The body is passed
// on as json.RawMessage so Registry.Call parses it once, with UseNumber.
func (s *Server) call(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "body too large"})
			return
		}
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "cannot read body"})
		return
	}

	var params any // nil means a zero-argument call
	if len(body) > 0 {
		params = json.RawMessage(body)
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), s.cfg.CallTimeout)
	defer cancel()

	out, err := s.caller.Call(ctx, c.Param("flavour"), c.Param("method"), params)
	if err != nil {
		status, msg := mapError(err)
		if status >= http.StatusInternalServerError {
			s.log.Error("call failed", "flavour", c.Param("flavour"), "method", c.Param("method"), "err", err)
		}
		c.AbortWithStatusJSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"result": "0x" + hex.EncodeToString(out)})
}

func mapError(err error) (int, string) {
	switch {
	case errors.Is(err, blockchain.ErrPluginNotFound),
		errors.Is(err, blockchain.ErrUnknownMethod):
		return http.StatusNotFound, err.Error()
	case errors.Is(err, blockchain.ErrInvalidCallArgs):
		return http.StatusUnprocessableEntity, err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "upstream call timed out"
	case errors.Is(err, blockchain.ErrCallFailed):
		// RPC details stay in the logs, not in the response.
		return http.StatusBadGateway, "call failed"
	}
	return http.StatusInternalServerError, "internal error"
}
