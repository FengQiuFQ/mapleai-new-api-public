/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package relay

import (
	"bufio"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// mapleProxiedImageTypes are the only types the Midjourney image proxy serves.
// SVG and anything a browser could render as a document are refused, so an
// upstream answer can never run script on this origin.
var mapleProxiedImageTypes = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/webp": {},
	"image/gif":  {},
	"image/avif": {},
}

// mapleProxiedImageType returns the type to serve: the declared type when it
// is an allowed raster type, else the sniffed type when that is, else "".
func mapleProxiedImageType(declared string, head []byte) string {
	if mediaType, _, err := mime.ParseMediaType(declared); err == nil {
		mediaType = strings.ToLower(mediaType)
		if _, ok := mapleProxiedImageTypes[mediaType]; ok {
			return mediaType
		}
	}
	sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";")
	if _, ok := mapleProxiedImageTypes[sniffed]; ok {
		return sniffed
	}
	return ""
}

// mapleServeMidjourneyImage streams an upstream image answer to the client.
// An upstream error body is not echoed (it may name the upstream), and the
// image is served with nosniff and a sandboxing Content-Security-Policy.
func mapleServeMidjourneyImage(c *gin.Context, resp *http.Response) {
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		c.JSON(resp.StatusCode, gin.H{
			"error": "http_get_image_failed",
		})
		return
	}
	reader := bufio.NewReaderSize(resp.Body, 512)
	head, _ := reader.Peek(512)
	contentType := mapleProxiedImageType(resp.Header.Get("Content-Type"), head)
	if contentType == "" {
		c.JSON(http.StatusBadGateway, gin.H{
			"error": "unsupported_image_type",
		})
		return
	}
	header := c.Writer.Header()
	header.Set("Content-Type", contentType)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	if _, err := io.Copy(c.Writer, reader); err != nil {
		log.Println(common.LogText("Failed to stream image: %v", err))
	}
}
