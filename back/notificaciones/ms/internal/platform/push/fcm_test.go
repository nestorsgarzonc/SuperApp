package push

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWebpush(t *testing.T) {
	testCases := []struct {
		name         string
		webURL       string
		link         string
		expectedLink string
		expectedNil  bool
	}{
		{
			name:         "should return no webpush config when WEB_APP_URL is not set",
			link:         "/visitors/1",
			expectedNil:  true,
			expectedLink: "",
		},
		{
			name:         "should join the web url and the link when the link is a relative path",
			webURL:       "https://app.example.com",
			link:         "/visitors/1",
			expectedLink: "https://app.example.com/visitors/1",
			expectedNil:  false,
		},
		{
			name:         "should fall back to /notificaciones when the link is empty",
			webURL:       "https://app.example.com",
			link:         "",
			expectedLink: "https://app.example.com/notificaciones",
			expectedNil:  false,
		},
		{
			name:         "should fall back to /notificaciones when the link points to another host",
			webURL:       "https://app.example.com",
			link:         "https://evil.example",
			expectedLink: "https://app.example.com/notificaciones",
			expectedNil:  false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := &FCM{webURL: tc.webURL}

			config := f.webpush(tc.link)

			if tc.expectedNil {
				assert.Nil(t, config)
				return
			}
			assert.Equal(t, tc.expectedLink, config.FCMOptions.Link)
		})
	}
}
