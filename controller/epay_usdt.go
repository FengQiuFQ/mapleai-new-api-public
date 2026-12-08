package controller

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"golang.org/x/net/html"
)

type epayUSDTTransfer struct {
	Amount    string `json:"amount"`
	Network   string `json:"network"`
	Address   string `json:"address"`
	ExpiresAt int64  `json:"expires_at"`
}

var (
	epayUSDTInit    = regexp.MustCompile(`(?s)\bPayment\.init\(\s*(\{[^{}]+\})\s*\)`)
	epayUSDTKey     = regexp.MustCompile(`([,{]\s*)([a-z_]+)\s*:`)
	epayUSDTAddress = regexp.MustCompile(`^T[1-9A-HJ-NP-Za-km-z]{33}$`)
	epayUSDTAmount  = regexp.MustCompile(`^[0-9]{1,12}(?:\.[0-9]{1,6})?$`)
)

func validEpayUSDTTransfer(transfer *epayUSDTTransfer) bool {
	if transfer == nil || transfer.Network != "TRC20" || !epayUSDTAddress.MatchString(transfer.Address) || !epayUSDTAmount.MatchString(transfer.Amount) || transfer.ExpiresAt <= 0 {
		return false
	}
	amount, err := decimal.NewFromString(transfer.Amount)
	return err == nil && amount.IsPositive()
}

// Only the observed checkout data is read. No remote JavaScript executes, and
// both its checkout ID and return URL must belong to the verified gateway order.
func epayCashierUSDTPage(body []byte, current, gateway *url.URL, tradeNo string) (*epayUSDTTransfer, error) {
	invalid := errors.New("invalid_usdt_instruction")
	document, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, invalid
	}
	var token, network, address, amount, config string
	var containers, addresses, amounts, configs int
	var walk func(*html.Node, bool)
	walk = func(node *html.Node, payment bool) {
		if node.Type == html.ElementNode {
			if strings.Contains(" "+cashierAttr(node, "class")+" ", " payment-container ") {
				containers++
				token, network = cashierAttr(node, "data-token"), cashierAttr(node, "data-network")
				payment = true
			}
			if payment && (cashierAttr(node, "id") == "payAmount" || cashierAttr(node, "id") == "walletAddress") {
				var text strings.Builder
				for child := range node.Descendants() {
					if child.Type == html.TextNode {
						text.WriteString(child.Data)
					}
				}
				if cashierAttr(node, "id") == "payAmount" {
					amounts++
					amount = strings.TrimSpace(text.String())
				} else {
					addresses++
					address = strings.TrimSpace(text.String())
				}
			}
			if node.Data == "script" && cashierAttr(node, "src") == "" && node.FirstChild != nil {
				for _, match := range epayUSDTInit.FindAllStringSubmatch(node.FirstChild.Data, -1) {
					configs++
					config = match[1]
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, payment)
		}
	}
	walk(document, false)
	if containers != 1 || amounts != 1 || addresses != 1 || configs != 1 || len(config) > 4096 || token != "USDT" || network != "TRC20" {
		return nil, invalid
	}
	// Quote only object keys, then use the normal JSON decoder. Dynamic values,
	// expressions and malformed strings are not checkout data.
	values := map[string]string{}
	matches := epayUSDTKey.FindAllStringSubmatch(config, -1)
	seen := map[string]bool{}
	for _, match := range matches {
		if seen[match[2]] {
			return nil, invalid
		}
		seen[match[2]] = true
	}
	if common.Unmarshal([]byte(epayUSDTKey.ReplaceAllString(config, `${1}"${2}":`)), &values) != nil {
		return nil, invalid
	}
	remaining, err := strconv.ParseInt(values["expire"], 10, 64)
	if err != nil || remaining <= 0 || remaining > 86400 {
		return nil, invalid
	}
	transfer := &epayUSDTTransfer{Amount: values["amount"], Network: network, Address: values["address"], ExpiresAt: time.Now().Unix() + min(remaining, int64(epayPaymentViewTTL/time.Second))}
	if !validEpayUSDTTransfer(transfer) || address != transfer.Address || amount != transfer.Amount+" USDT" {
		return nil, invalid
	}
	checkoutID := values["trade_id"]
	if len(checkoutID) > 128 || !epayNativeToken(checkoutID, false) || strings.TrimSuffix(current.Path, "/") != "/pay/checkout-counter/"+checkoutID || current.RawQuery != "" {
		return nil, invalid
	}
	returned, allowed := epayCashierAllowedURL(gateway, values["return_url"])
	if !allowed || strings.TrimSuffix(returned.Path, "/") != "/pay/return/"+tradeNo || returned.RawQuery != "" {
		return nil, invalid
	}
	return transfer, nil
}
