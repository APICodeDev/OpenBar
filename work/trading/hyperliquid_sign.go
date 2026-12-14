package trading

// Lightweight Hyperliquid L1 action signing. It intentionally avoids
// go-ethereum: only secp256k1, legacy Keccak and msgpack (field order matters)
// are needed, keeping the desktop binary small.

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	secpecdsa "github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"github.com/vmihailenco/msgpack/v5"
	"golang.org/x/crypto/sha3"
)

type hlSignature struct {
	R string `json:"r"`
	S string `json:"s"`
	V int    `json:"v"`
}

type hlOrderTypeLimit struct {
	Tif string `msgpack:"tif" json:"tif"`
}

type hlOrderTypeTrigger struct {
	IsMarket  bool   `msgpack:"isMarket" json:"isMarket"`
	TriggerPx string `msgpack:"triggerPx" json:"triggerPx"`
	Tpsl      string `msgpack:"tpsl" json:"tpsl"`
}

type hlOrderType struct {
	Limit   *hlOrderTypeLimit   `msgpack:"limit,omitempty" json:"limit,omitempty"`
	Trigger *hlOrderTypeTrigger `msgpack:"trigger,omitempty" json:"trigger,omitempty"`
}

type hlOrderWire struct {
	Asset      int         `msgpack:"a" json:"a"`
	IsBuy      bool        `msgpack:"b" json:"b"`
	Price      string      `msgpack:"p" json:"p"`
	Size       string      `msgpack:"s" json:"s"`
	ReduceOnly bool        `msgpack:"r" json:"r"`
	OrderType  hlOrderType `msgpack:"t" json:"t"`
	Cloid      *string     `msgpack:"c,omitempty" json:"c,omitempty"`
}

type hlOrderAction struct {
	Type     string        `msgpack:"type" json:"type"`
	Orders   []hlOrderWire `msgpack:"orders" json:"orders"`
	Grouping string        `msgpack:"grouping" json:"grouping"`
}

type hlCancel struct {
	Asset   int   `msgpack:"a" json:"a"`
	OrderID int64 `msgpack:"o" json:"o"`
}

type hlCancelByCloid struct {
	Asset int    `msgpack:"asset" json:"asset"`
	Cloid string `msgpack:"cloid" json:"cloid"`
}

type hlCancelAction struct {
	Type    string `msgpack:"type" json:"type"`
	Cancels []any  `msgpack:"cancels" json:"cancels"`
}

func keccak256(parts ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	return h.Sum(nil)
}

func abiWord(v []byte) []byte {
	w := make([]byte, 32)
	copy(w[32-len(v):], v)
	return w
}

func abiUint(v uint64) []byte {
	w := make([]byte, 32)
	binary.BigEndian.PutUint64(w[24:], v)
	return w
}

// hlActionHash mirrors the Python SDK: msgpack(action, insertion order) ||
// nonce(8, big endian) || vault flag 0x00, then keccak256.
func hlActionHash(action any, nonce int64) ([]byte, error) {
	var buf bytes.Buffer
	enc := msgpack.NewEncoder(&buf)
	enc.UseCompactInts(true)
	if e := enc.Encode(action); e != nil {
		return nil, e
	}
	if nonce < 0 {
		return nil, errors.New("Invalid Hyperliquid nonce")
	}
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], uint64(nonce))
	data := append(buf.Bytes(), stamp[:]...)
	data = append(data, 0x00) // no vault address
	return keccak256(data), nil
}

// hlSignDigest builds the EIP-712 digest Hyperliquid signs for an L1 action.
func hlSignDigest(action any, nonce int64, mainnet bool) ([]byte, error) {
	hash, e := hlActionHash(action, nonce)
	if e != nil {
		return nil, e
	}
	source := "b" // testnet
	if mainnet {
		source = "a"
	}
	// Phantom agent EIP-712 typed data:
	// domain: Exchange(string), "1", chainId 1337, zero verifying contract
	// struct: Agent(string source, bytes32 connectionId)
	domainType := keccak256([]byte("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"))
	agentType := keccak256([]byte("Agent(string source,bytes32 connectionId)"))
	domainSep := keccak256(domainType, keccak256([]byte("Exchange")), keccak256([]byte("1")), abiUint(1337), make([]byte, 32))
	structHash := keccak256(agentType, keccak256([]byte(source)), abiWord(hash))
	return keccak256([]byte{0x19, 0x01}, domainSep, structHash), nil
}

func hlSignAction(priv *secp256k1.PrivateKey, action any, nonce int64, mainnet bool) (hlSignature, error) {
	digest, e := hlSignDigest(action, nonce, mainnet)
	if e != nil {
		return hlSignature{}, e
	}

	// Use the library's compact-signature helper instead of recovering the
	// public key by trial. SignCompact applies the canonical low-s rule and
	// returns the correct recovery id in the header byte. The previous manual
	// loop compared the `compressed` flag from RecoverCompact, which is always
	// false for recovery codes 27..30, so V was stuck at 27 for every action.
	// About half of Ethereum/Hyperliquid signatures need V=28; sending 27 made
	// those orders/cancels fail signature verification on the exchange.
	compact := secpecdsa.SignCompact(priv, digest, true)
	// With compressed=true the header is 27 + 4 + recovery id. Ethereum's V
	// is just 27 + recovery id (no compressed bit), so strip the 4 here.
	recovery := int(compact[0]) - compactSigOffset - compactSigCompressedBit
	return hlSignature{
		R: "0x" + hex.EncodeToString(compact[1:33]),
		S: "0x" + hex.EncodeToString(compact[33:65]),
		V: recovery + compactSigOffset,
	}, nil
}

const (
	// compactSigOffset is the Ethereum recovery-id offset (27 for V=0).
	compactSigOffset        = 27
	compactSigCompressedBit = 4
)

func hlPrivateKey(secret string) (*secp256k1.PrivateKey, error) {
	key := strings.TrimPrefix(strings.TrimSpace(secret), "0x")
	b, e := hex.DecodeString(key)
	if e != nil || len(b) != 32 {
		return nil, errors.New("Invalid Hyperliquid private key")
	}
	return secp256k1.PrivKeyFromBytes(b), nil
}

// hlWirePrice rounds a price onto Hyperliquid's tick. The venue requires both
// at most five significant figures (one unit in the fourth decimal place below
// the price's magnitude) and no more than 6-szDecimals decimals. Taking the
// coarser of the two keeps large prices on their 5-figure tick and stops a low
// price such as 0.012345 (szDecimals=1) from being wired with too many decimals,
// which the venue rejects as "Order has invalid price".
func hlWirePrice(s string, szDecimals int) (string, error) {
	f, e := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return "", errors.New("Invalid Hyperliquid price")
	}
	tick := math.Pow10(int(math.Floor(math.Log10(f))) - 4)
	if maxDecimals := 6 - szDecimals; maxDecimals < 6 {
		if maxDecimals < 0 {
			maxDecimals = 0
		}
		if min := math.Pow10(-maxDecimals); tick < min {
			tick = min
		}
	}
	rounded := math.Round(f/tick) * tick
	out := strconv.FormatFloat(rounded, 'f', 8, 64)
	return strings.TrimRight(strings.TrimRight(out, "0"), "."), nil
}

// hlSpotWirePrice applies Hyperliquid's spot rules: at most five
// significant figures and no more than 8 - szDecimals decimal places.
func hlSpotWirePrice(s string, szDecimals int) (string, error) {
	f, e := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return "", errors.New("Invalid Hyperliquid spot price")
	}
	tick := math.Pow10(int(math.Floor(math.Log10(f))) - 4)
	maxDecimals := 8 - szDecimals
	if maxDecimals < 0 {
		maxDecimals = 0
	}
	if min := math.Pow10(-maxDecimals); tick < min {
		tick = min
	}
	rounded := math.Round(f/tick) * tick
	out := strconv.FormatFloat(rounded, 'f', 8, 64)
	return strings.TrimRight(strings.TrimRight(out, "0"), "."), nil
}

// hlSpotWireSize rounds a base-coin amount onto the spot token's size step.
func hlSpotWireSize(s string, szDecimals int) (string, error) {
	f, e := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return "", errors.New("Invalid Hyperliquid spot amount")
	}
	scale := math.Pow10(max(szDecimals, 0))
	rounded := math.Round(f*scale) / scale
	out := strconv.FormatFloat(rounded, 'f', 8, 64)
	out = strings.TrimRight(strings.TrimRight(out, "0"), ".")
	if out == "" || out == "0" {
		return "", errors.New("Hyperliquid spot amount is below the size step")
	}
	return out, nil
}

func hlWireFloat(s string) (string, error) {
	if !number(s) {
		return "", errors.New("Invalid Hyperliquid amount")
	}
	// Keep at most 8 decimals, matching the SDK's float_to_wire.
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 > 8 {
		s = s[:i+9]
	}
	// Only strip trailing zeros when there is a decimal point. Stripping the
	// zeros of an integer ("100" -> "1", "1000" -> "1") would wire a tenth or a
	// hundredth of the intended size and silently under-fill the order.
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "" || s == "-0" {
		s = "0"
	}
	return s, nil
}
