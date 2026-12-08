package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func NativeTokenCount(c *gin.Context, format types.RelayFormat) {
	if err := relay.NativeTokenCount(c, format); err != nil {
		logger.LogError(c, common.LogText("token counting error: %s", common.LocalLogPreview(err.Error())))
		service.MapleWriteRelayError(c, format, nil, err)
	}
}
