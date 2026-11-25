package common_test

import (
	"bytes"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	cmn "github.com/cosmos/evm/precompiles/common"
	cmnmocks "github.com/cosmos/evm/precompiles/common/mocks"
	testutil "github.com/cosmos/evm/testutil"
	testconstants "github.com/cosmos/evm/testutil/constants"
	precisebanktypes "github.com/cosmos/evm/x/precisebank/types"
	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/cosmos/evm/x/vm/types/mocks"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdktestutil "github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

func setupBalanceHandlerTest(t *testing.T) {
	t.Helper()

	sdk.GetConfig().SetBech32PrefixForAccount(testconstants.ExampleBech32Prefix, "")
	configurator := evmtypes.NewEVMConfigurator()
	configurator.ResetTestConfig()
	require.NoError(t, configurator.WithEVMCoinInfo(testconstants.ExampleChainCoinInfo[testconstants.ExampleChainID]).Configure())
}

func TestParseAddress(t *testing.T) {
	testCases := []struct {
		name      string
		maleate   func() (sdk.AccAddress, sdk.Event)
		key       string
		expBypass bool
		expError  bool
	}{
		{
			name: "valid address",
			maleate: func() (sdk.AccAddress, sdk.Event) {
				_, addrs, err := testutil.GeneratePrivKeyAddressPairs(1)
				require.NoError(t, err)

				return addrs[0], sdk.NewEvent(
					banktypes.EventTypeCoinSpent,
					sdk.NewAttribute(banktypes.AttributeKeySpender, addrs[0].String()),
				)
			},
			key:      banktypes.AttributeKeySpender,
			expError: false,
		},
		{
			name: "missing attribute",
			maleate: func() (sdk.AccAddress, sdk.Event) {
				return sdk.AccAddress{}, sdk.NewEvent(banktypes.EventTypeCoinSpent)
			},
			key:      banktypes.AttributeKeySpender,
			expError: true,
		},
		{
			name: "invalid address",
			maleate: func() (sdk.AccAddress, sdk.Event) {
				return sdk.AccAddress{}, sdk.NewEvent(
					banktypes.EventTypeCoinSpent,
					sdk.NewAttribute(banktypes.AttributeKeySpender, "invalid"),
				)
			},
			key:      banktypes.AttributeKeySpender,
			expError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setupBalanceHandlerTest(t)

			ethAddr, event := tc.maleate()

			addr, err := cmn.ParseAddress(event, tc.key)
			if tc.expError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, addr, ethAddr)
			}
		})
	}
}

func TestParseAmount(t *testing.T) {
	testCases := []struct {
		name     string
		chainID  testconstants.ChainID
		maleate  func() sdk.Event
		expAmt   *uint256.Int
		expError bool
	}{
		{
			name:    "valid amount",
			chainID: testconstants.ExampleChainID,
			maleate: func() sdk.Event {
				coinStr := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 5)).String()
				return sdk.NewEvent("bank", sdk.NewAttribute(sdk.AttributeKeyAmount, coinStr))
			},
			expAmt: uint256.NewInt(5),
		},
		{
			name:    "unrelated denom is ignored",
			chainID: testconstants.ExampleChainID,
			maleate: func() sdk.Event {
				coinStr := sdk.NewCoins(sdk.NewInt64Coin("foobar", 7)).String()
				return sdk.NewEvent("bank", sdk.NewAttribute(sdk.AttributeKeyAmount, coinStr))
			},
			expAmt: uint256.NewInt(0),
		},
		{
			name:    "base denom is scaled to 18 decimals",
			chainID: testconstants.SixDecimalsChainID,
			maleate: func() sdk.Event {
				coinStr := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 100)).String()
				return sdk.NewEvent("bank", sdk.NewAttribute(sdk.AttributeKeyAmount, coinStr))
			},
			expAmt: uint256.NewInt(100_000_000_000_000),
		},
		{
			name:    "extended denom is taken as is",
			chainID: testconstants.SixDecimalsChainID,
			maleate: func() sdk.Event {
				coinStr := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinExtendedDenom(), 500)).String()
				return sdk.NewEvent("bank", sdk.NewAttribute(sdk.AttributeKeyAmount, coinStr))
			},
			expAmt: uint256.NewInt(500),
		},
		{
			name:    "base and extended denoms are summed",
			chainID: testconstants.SixDecimalsChainID,
			maleate: func() sdk.Event {
				coinStr := sdk.NewCoins(
					sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 100),
					sdk.NewInt64Coin(evmtypes.GetEVMCoinExtendedDenom(), 500),
				).String()
				return sdk.NewEvent("bank", sdk.NewAttribute(sdk.AttributeKeyAmount, coinStr))
			},
			expAmt: uint256.NewInt(100_000_000_000_500),
		},
		{
			name:    "missing amount",
			chainID: testconstants.ExampleChainID,
			maleate: func() sdk.Event {
				return sdk.NewEvent("bank")
			},
			expError: true,
		},
		{
			name:    "invalid coins",
			chainID: testconstants.ExampleChainID,
			maleate: func() sdk.Event {
				return sdk.NewEvent("bank", sdk.NewAttribute(sdk.AttributeKeyAmount, "invalid"))
			},
			expError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			configurator := evmtypes.NewEVMConfigurator()
			configurator.ResetTestConfig()
			require.NoError(t, configurator.WithEVMCoinInfo(testconstants.ExampleChainCoinInfo[tc.chainID]).Configure())

			amt, err := cmn.ParseAmount(tc.maleate())
			if tc.expError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.expAmt.String(), amt.String())
		})
	}
}

func TestAfterBalanceChange(t *testing.T) {
	setupBalanceHandlerTest(t)

	storeKey := storetypes.NewKVStoreKey("test")
	tKey := storetypes.NewTransientStoreKey("test_t")
	ctx := sdktestutil.DefaultContext(storeKey, tKey)

	stateDB := statedb.New(ctx, mocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())

	_, addrs, err := testutil.GeneratePrivKeyAddressPairs(2)
	require.NoError(t, err)
	spenderAcc := addrs[0]
	receiverAcc := addrs[1]
	spender := common.BytesToAddress(spenderAcc)
	receiver := common.BytesToAddress(receiverAcc)

	// initial balance for spender
	stateDB.AddBalance(spender, uint256.NewInt(5), tracing.BalanceChangeUnspecified)

	bankKeeper := cmnmocks.NewBankKeeper(t)
	precisebankModuleAccAddr := authtypes.NewModuleAddress(precisebanktypes.ModuleName)
	bankKeeper.Mock.On("BlockedAddr", mock.AnythingOfType("types.AccAddress")).Return(func(addr sdk.AccAddress) bool {
		// NOTE: In principle, all blockedAddresses configured in app.go should be checked.
		// However, for the sake of simplicity in this test, we assume a scenario where
		// only the precisebank module account is treated as a blockedAddress.
		return addr.Equals(precisebankModuleAccAddr)
	})
	bhf := cmn.NewBalanceHandlerFactory(bankKeeper)
	bh := bhf.NewBalanceHandler()
	bh.BeforeBalanceChange(ctx)

	coins := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 3))
	ctx.EventManager().EmitEvents(sdk.Events{
		banktypes.NewCoinSpentEvent(spenderAcc, coins),
		banktypes.NewCoinReceivedEvent(receiverAcc, coins),
	})

	err = bh.AfterBalanceChange(ctx, stateDB)
	require.NoError(t, err)

	require.Equal(t, "2", stateDB.GetBalance(spender).String())
	require.Equal(t, "3", stateDB.GetBalance(receiver).String())
}

// TestAfterBalanceChangeSkips32ByteAddress is a regression test for the distribution
// precompile 32-byte withdraw address supply inflation. A 32-byte SDK account (e.g. a
// bech32 withdraw address, module, or CosmWasm contract account) must NOT be mirrored
// into the StateDB, because common.BytesToAddress would truncate it to its trailing 20
// bytes and the StateDB commit would mint a duplicate balance to that EVM account,
// inflating the native token supply.
func TestAfterBalanceChangeSkips32ByteAddress(t *testing.T) {
	setupBalanceHandlerTest(t)

	storeKey := storetypes.NewKVStoreKey("test")
	tKey := storetypes.NewTransientStoreKey("test_t")
	ctx := sdktestutil.DefaultContext(storeKey, tKey)

	stateDB := statedb.New(ctx, mocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())

	// 32-byte account; its trailing 20 bytes are what common.BytesToAddress would derive.
	receiverAcc := sdk.AccAddress(bytes.Repeat([]byte{0xAB}, 32))
	require.Len(t, receiverAcc, 32)
	trailing20 := common.BytesToAddress(receiverAcc.Bytes())

	bankKeeper := cmnmocks.NewBankKeeper(t)
	precisebankModuleAccAddr := authtypes.NewModuleAddress(precisebanktypes.ModuleName)
	// The address is skipped before the blocked-address check, so it may never be consulted
	bankKeeper.Mock.On("BlockedAddr", mock.AnythingOfType("types.AccAddress")).Return(func(addr sdk.AccAddress) bool {
		return addr.Equals(precisebankModuleAccAddr)
	}).Maybe()
	bhf := cmn.NewBalanceHandlerFactory(bankKeeper)
	bh := bhf.NewBalanceHandler()
	bh.BeforeBalanceChange(ctx)

	stateDB.AddBalance(trailing20, uint256.NewInt(11), tracing.BalanceChangeUnspecified)

	coinsReceived := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 7))
	coinsSpent := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 3))
	ctx.EventManager().EmitEvents(sdk.Events{
		banktypes.NewCoinReceivedEvent(receiverAcc, coinsReceived),
		banktypes.NewCoinSpentEvent(receiverAcc, coinsSpent),
		sdk.NewEvent(
			precisebanktypes.EventTypeFractionalBalanceChange,
			sdk.NewAttribute(precisebanktypes.AttributeKeyAddress, receiverAcc.String()),
			sdk.NewAttribute(precisebanktypes.AttributeKeyDelta, "5"),
		),
	})

	err := bh.AfterBalanceChange(ctx, stateDB)
	require.NoError(t, err)

	require.Equal(t, "11", stateDB.GetBalance(trailing20).String())
}

func TestAfterBalanceChangeSkipsNonEVMAddresses(t *testing.T) {
	testCases := []struct {
		name   string
		length int
	}{
		{name: "1 byte", length: 1},
		{name: "19 bytes", length: 19},
		{name: "20 bytes", length: common.AddressLength},
		{name: "21 bytes", length: 21},
		{name: "32 bytes", length: 32},
		{name: "255 bytes", length: 255},
	}

	for _, tc := range testCases {
		for _, eventType := range []string{banktypes.EventTypeCoinSpent, banktypes.EventTypeCoinReceived, precisebanktypes.EventTypeFractionalBalanceChange} {
			t.Run(tc.name+"/"+eventType, func(t *testing.T) {
				setupBalanceHandlerTest(t)

				storeKey := storetypes.NewKVStoreKey("test")
				tKey := storetypes.NewTransientStoreKey("test_t")
				ctx := sdktestutil.DefaultContext(storeKey, tKey)
				stateDB := statedb.New(ctx, mocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())

				addr := sdk.AccAddress(make([]byte, tc.length))
				for i := range addr {
					addr[i] = byte(i + 1)
				}
				evmAddr := common.BytesToAddress(addr.Bytes())
				stateDB.AddBalance(evmAddr, uint256.NewInt(5), tracing.BalanceChangeUnspecified)

				bankKeeper := cmnmocks.NewBankKeeper(t)
				bankKeeper.Mock.On("BlockedAddr", mock.AnythingOfType("types.AccAddress")).Return(false).Maybe()
				bh := cmn.NewBalanceHandlerFactory(bankKeeper).NewBalanceHandler()
				bh.BeforeBalanceChange(ctx)

				coins := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 3))
				switch eventType {
				case banktypes.EventTypeCoinSpent:
					ctx.EventManager().EmitEvent(banktypes.NewCoinSpentEvent(addr, coins))
				case banktypes.EventTypeCoinReceived:
					ctx.EventManager().EmitEvent(banktypes.NewCoinReceivedEvent(addr, coins))
				default:
					ctx.EventManager().EmitEvent(precisebanktypes.NewEventFractionalBalanceChange(addr, sdkmath.NewInt(0), sdkmath.NewInt(3)))
				}

				require.NoError(t, bh.AfterBalanceChange(ctx, stateDB))

				expectedBalance := "5"
				if tc.length == common.AddressLength {
					if eventType == banktypes.EventTypeCoinSpent {
						expectedBalance = "2"
					} else {
						expectedBalance = "8"
					}
				}
				require.Equal(t, expectedBalance, stateDB.GetBalance(evmAddr).String())
			})
		}
	}
}

func TestAfterBalanceChangeErrors(t *testing.T) {
	setupBalanceHandlerTest(t)

	storeKey := storetypes.NewKVStoreKey("test")
	tKey := storetypes.NewTransientStoreKey("test_t")
	ctx := sdktestutil.DefaultContext(storeKey, tKey)
	stateDB := statedb.New(ctx, mocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())

	_, addrs, err := testutil.GeneratePrivKeyAddressPairs(1)
	require.NoError(t, err)
	addr := addrs[0]

	bankKeeper := cmnmocks.NewBankKeeper(t)
	precisebankModuleAccAddr := authtypes.NewModuleAddress(precisebanktypes.ModuleName)
	bankKeeper.Mock.On("BlockedAddr", mock.AnythingOfType("types.AccAddress")).Return(func(addr sdk.AccAddress) bool {
		// NOTE: In principle, all blockedAddresses configured in app.go should be checked.
		// However, for the sake of simplicity in this test, we assume a scenario where
		// only the precisebank module account is treated as a blockedAddress.
		return addr.Equals(precisebankModuleAccAddr)
	})
	bhf := cmn.NewBalanceHandlerFactory(bankKeeper)
	bh := bhf.NewBalanceHandler()
	bh.BeforeBalanceChange(ctx)

	// invalid address in event
	coins := sdk.NewCoins(sdk.NewInt64Coin(evmtypes.GetEVMCoinDenom(), 1))
	ctx.EventManager().EmitEvent(banktypes.NewCoinSpentEvent(addr, coins))
	ctx.EventManager().Events()[len(ctx.EventManager().Events())-1].Attributes[0].Value = "invalid"
	err = bh.AfterBalanceChange(ctx, stateDB)
	require.Error(t, err)

	// reset events
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	bh.BeforeBalanceChange(ctx)

	// invalid amount
	ev := sdk.NewEvent(banktypes.EventTypeCoinSpent,
		sdk.NewAttribute(banktypes.AttributeKeySpender, addr.String()),
		sdk.NewAttribute(sdk.AttributeKeyAmount, "invalid"))
	ctx.EventManager().EmitEvent(ev)
	err = bh.AfterBalanceChange(ctx, stateDB)
	require.Error(t, err)
}
