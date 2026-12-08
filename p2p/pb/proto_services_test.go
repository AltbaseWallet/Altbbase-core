package pb

import (
	reflect "reflect"
	"testing"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeDecodeRequest(t *testing.T) {
	t.Skip("Fix broken test")
	loc := common.Location{0, 0}

	hash := &common.Hash{}
	hash.SetBytes([]byte("mockHash"))

	id := uint32(1)

	//TODO: Add transaction, workobject and header to test cases
	testCases := []struct {
		name         string
		input        interface{}
		expectedType reflect.Type
	}{
		{
			name:         "Hash",
			input:        common.Hash{},
			expectedType: reflect.TypeOf(common.Hash{}),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Encode the AltbaseRequest
			data, err := EncodeAltbaseRequest(id, loc, *hash, tc.input)
			require.NoError(t, err)

			// Decode the AltbaseRequest
			altbaseMsg, err := DecodeAltbaseMessage(data)
			if err != nil {
				t.Fatal(err)
			}
			decodedId, decodedType, decodedLocation, decodedHash, err := DecodeAltbaseRequest(altbaseMsg.GetRequest())
			assert.NoError(t, err)
			assert.Equal(t, id, decodedId)
			assert.Equal(t, loc, decodedLocation)
			assert.Equal(t, hash, decodedHash)
			assert.IsType(t, tc.expectedType, reflect.TypeOf(decodedType))
		})
	}
}

func TestDecodeAltbaseRequestRejectsNil(t *testing.T) {
	_, _, _, _, err := DecodeAltbaseRequest(nil)
	require.Error(t, err)
}

func TestDecodeAltbaseResponseRejectsNil(t *testing.T) {
	_, _, err := DecodeAltbaseResponse(nil)
	require.Error(t, err)
}

func TestEncodeAltbaseResponseBlockHash(t *testing.T) {
	hash := common.Hash{1, 2, 3}
	encoded, err := EncodeAltbaseResponse(7, common.Location{}, &hash, &hash)
	require.NoError(t, err)
	message, err := DecodeAltbaseMessage(encoded)
	require.NoError(t, err)
	id, decoded, err := DecodeAltbaseResponse(message.GetResponse())
	require.NoError(t, err)
	require.Equal(t, uint32(7), id)
	require.Equal(t, hash, decoded)
	var missing *common.Hash
	encoded, err = EncodeAltbaseResponse(8, common.Location{}, &hash, missing)
	require.NoError(t, err)
	message, err = DecodeAltbaseMessage(encoded)
	require.NoError(t, err)
	_, decoded, err = DecodeAltbaseResponse(message.GetResponse())
	require.NoError(t, err)
	require.Equal(t, common.Hash{}, decoded)
}

func TestEmptyWorkObjectResponseRoundTrip(t *testing.T) {
	for _, test := range []struct {
		name string
		view interface{}
	}{
		{"header", &types.WorkObjectHeaderView{}},
		{"block", &types.WorkObjectBlockView{}},
		{"blocks", []*types.WorkObjectBlockView{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := EncodeAltbaseResponse(42, common.Location{0, 0}, test.view, nil)
			require.NoError(t, err)
			message, err := DecodeAltbaseMessage(encoded)
			require.NoError(t, err)
			id, result, err := DecodeAltbaseResponse(message.GetResponse())
			require.Equal(t, uint32(42), id)
			require.Nil(t, result)
			require.ErrorIs(t, err, EmptyResponse)
		})
	}
}
