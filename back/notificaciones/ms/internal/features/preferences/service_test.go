package preferences

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/notificaciones/internal/platform/apperr"
	"superapp/notificaciones/internal/testdoubles/fake"
	"superapp/notificaciones/internal/testutil"
)

func TestCategories(t *testing.T) {
	testCases := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "should know every category when it is one of the declared ones",
			check: func(t *testing.T) {
				for _, c := range []string{CategorySOS, CategoryCall, CategoryVisitor, CategoryReservation, CategoryVote, CategoryAccount} {
					assert.True(t, IsKnown(c), c)
				}
			},
		},
		{
			name: "should not know a category when it was never declared",
			check: func(t *testing.T) {
				assert.False(t, IsKnown("AMENITY"))
			},
		},
		{
			name: "should map each category to its group when asking for GroupOf",
			check: func(t *testing.T) {
				assert.Equal(t, GroupIntercom, GroupOf(CategoryCall))
				assert.Equal(t, GroupVotes, GroupOf(CategoryVote))
			},
		},
		{
			name: "should return the categories of the groups when asking for CategoriesOf",
			check: func(t *testing.T) {
				assert.Equal(t, []string{CategoryAssembly, CategoryVote}, CategoriesOf([]string{GroupAssemblies, GroupVotes}))
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t)
		})
	}
}

func TestChecker_FilterRecipients(t *testing.T) {
	a, muted, b := uuid.New(), uuid.New(), uuid.New()
	testCases := []struct {
		name            string
		category        string
		recipients      []uuid.UUID
		setup           func(repo *fake.PreferencesRepo)
		expected        []uuid.UUID
		expectedQueries int
	}{
		{
			name:       "should suppress the muted user with a single query when the group is muted",
			category:   CategoryAnnouncement,
			recipients: []uuid.UUID{a, muted, b},
			setup: func(repo *fake.PreferencesRepo) {
				repo.Set(muted, GroupCommunity, false)
				repo.Set(b, GroupCommunity, true)
			},
			expected:        []uuid.UUID{a, b},
			expectedQueries: 1,
		},
		{
			name:       "should always deliver without hitting the database when the category is visitor",
			category:   CategoryVisitor,
			recipients: []uuid.UUID{muted},
			setup:      func(repo *fake.PreferencesRepo) { repo.Set(muted, GroupAccessControl, false) },
			expected:   []uuid.UUID{muted},
		},
		{
			name:       "should always deliver without hitting the database when the category is SOS",
			category:   CategorySOS,
			recipients: []uuid.UUID{muted},
			setup:      func(repo *fake.PreferencesRepo) { repo.Set(muted, GroupAccessControl, false) },
			expected:   []uuid.UUID{muted},
		},
		{
			name:       "should always deliver without hitting the database when the category is call",
			category:   CategoryCall,
			recipients: []uuid.UUID{muted},
			setup:      func(repo *fake.PreferencesRepo) { repo.Set(muted, GroupIntercom, false) },
			expected:   []uuid.UUID{muted},
		},
		{
			name:       "should always deliver without hitting the database when the category is account",
			category:   CategoryAccount,
			recipients: []uuid.UUID{muted},
			setup:      func(repo *fake.PreferencesRepo) { repo.Set(muted, GroupSystem, false) },
			expected:   []uuid.UUID{muted},
		},
		{
			name:            "should fail open and deliver to everyone when the repository errors",
			category:        CategoryReservation,
			recipients:      []uuid.UUID{a},
			setup:           func(repo *fake.PreferencesRepo) { repo.Err = errors.New("boom") },
			expected:        []uuid.UUID{a},
			expectedQueries: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := fake.NewPreferencesRepo()
			tc.setup(repo)

			out := NewChecker(repo).FilterRecipients(context.Background(), tc.recipients, tc.category)

			assert.Equal(t, tc.expected, out)
			assert.Equal(t, tc.expectedQueries, repo.Queries)
		})
	}
}

func TestService_GetPreferences(t *testing.T) {
	u := uuid.New()
	testCases := []struct {
		name     string
		setup    func(repo *fake.PreferencesRepo)
		expected []PreferenceItem
	}{
		{
			name: "should return the design order with defaults and locks when the user muted a mutable and a locked group",
			setup: func(repo *fake.PreferencesRepo) {
				repo.Set(u, GroupVotes, false)
				repo.Set(u, GroupAccessControl, false)
			},
			expected: []PreferenceItem{
				{Group: GroupAccessControl, Enabled: true, Locked: true},
				{Group: GroupIntercom, Enabled: true, Locked: true},
				{Group: GroupReservations, Enabled: true},
				{Group: GroupCommunity, Enabled: true},
				{Group: GroupAssemblies, Enabled: true},
				{Group: GroupVotes, Enabled: false},
			},
		},
		{
			name:  "should enable every group when the user has no saved preferences",
			setup: func(*fake.PreferencesRepo) {},
			expected: []PreferenceItem{
				{Group: GroupAccessControl, Enabled: true, Locked: true},
				{Group: GroupIntercom, Enabled: true, Locked: true},
				{Group: GroupReservations, Enabled: true},
				{Group: GroupCommunity, Enabled: true},
				{Group: GroupAssemblies, Enabled: true},
				{Group: GroupVotes, Enabled: true},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := fake.NewPreferencesRepo()
			tc.setup(repo)

			resp, err := NewService(repo).GetPreferences(context.Background(), u)

			require.NoError(t, err)
			assert.Equal(t, tc.expected, resp.Preferences)
		})
	}
}

func TestService_UpdatePreferences(t *testing.T) {
	testCases := []struct {
		name               string
		request            UpdatePreferencesRequest
		expectedValidation bool
		expectedRows       map[string]bool
	}{
		{
			name: "should save every group when the groups are mutable",
			request: UpdatePreferencesRequest{Preferences: []PreferenceUpdate{
				{Group: GroupVotes, Enabled: testutil.Ptr(false)},
				{Group: GroupReservations, Enabled: testutil.Ptr(true)},
			}},
			expectedRows: map[string]bool{GroupVotes: false, GroupReservations: true},
		},
		{
			name:               "should return a validation error when the request is empty",
			request:            UpdatePreferencesRequest{},
			expectedValidation: true,
		},
		{
			name:               "should return a validation error when the access control group is locked",
			request:            UpdatePreferencesRequest{Preferences: []PreferenceUpdate{{Group: GroupAccessControl, Enabled: testutil.Ptr(false)}}},
			expectedValidation: true,
		},
		{
			name:               "should return a validation error when the intercom group is locked",
			request:            UpdatePreferencesRequest{Preferences: []PreferenceUpdate{{Group: GroupIntercom, Enabled: testutil.Ptr(false)}}},
			expectedValidation: true,
		},
		{
			name:               "should return a validation error when the group is the system group",
			request:            UpdatePreferencesRequest{Preferences: []PreferenceUpdate{{Group: GroupSystem, Enabled: testutil.Ptr(false)}}},
			expectedValidation: true,
		},
		{
			name:               "should return a validation error when the group is unknown",
			request:            UpdatePreferencesRequest{Preferences: []PreferenceUpdate{{Group: "NOPE", Enabled: testutil.Ptr(false)}}},
			expectedValidation: true,
		},
		{
			name:               "should return a validation error when enabled is missing",
			request:            UpdatePreferencesRequest{Preferences: []PreferenceUpdate{{Group: GroupVotes}}},
			expectedValidation: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := fake.NewPreferencesRepo()
			user := uuid.New()

			err := NewService(repo).UpdatePreferences(context.Background(), user, tc.request)

			if tc.expectedValidation {
				assert.True(t, apperr.IsValidation(err))
				assert.Empty(t, repo.Rows)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.expectedRows, repo.Rows[user])
		})
	}
}
