package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSettings struct{}

func (fakeSettings) ReadOne(namespace, key string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(uint32(1)), nil
}

func TestColorSchemeReachesEverySubscriberThatAsks(t *testing.T) {
	sandbox(t)
	conn, err := dbus.Connect(privateBus(t))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	require.NoError(t, conn.Export(fakeSettings{}, portalPath, "org.freedesktop.portal.Settings"))
	_, err = conn.RequestName(portalName, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)

	bus := ipc.NewEventBus()
	m := New(bus)
	t.Cleanup(m.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	subscribe := func() *bufio.Scanner {
		near, far := net.Pipe()
		t.Cleanup(func() { near.Close(); far.Close() })
		require.NoError(t, far.SetReadDeadline(time.Now().Add(5*time.Second)))
		sub := bus.NewSubscriber(ctx, ipc.NewConnWriter(near))
		sub.Subscribe("colorScheme")
		go m.Subscribed([]string{"colorScheme"})
		return bufio.NewScanner(far)
	}
	scheme := func(lines *bufio.Scanner) string {
		require.True(t, lines.Scan(), "no colorScheme event")
		var event struct {
			Event string `json:"event"`
			Data  struct {
				Scheme string `json:"scheme"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(lines.Bytes(), &event))
		require.Equal(t, "colorScheme", event.Event)
		return event.Data.Scheme
	}

	first := subscribe()
	assert.Equal(t, "dark", scheme(first), "the first answer of the portal")

	second := subscribe()
	go func() {
		for first.Scan() {
		}
	}()
	assert.Equal(t, "dark", scheme(second), "the known preference")
}
