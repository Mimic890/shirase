package digest

import (
	"strings"
	"testing"
	"time"

	"github.com/Mimic890/shirase/internal/tracker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func news(id int64, kind, library, season string, owned, aired, total int) News {
	return News{
		EventID:     id,
		Kind:        kind,
		LibraryID:   "jf-" + library,
		LibraryName: library,
		TitleName:   season,
		SeasonIndex: 1,
		Owned:       owned,
		Aired:       aired,
		Total:       total,
		CoverURL:    "https://img.example.com/" + library + ".jpg",
		SiteURL:     "https://anilist.co/anime/" + library,
	}
}

func ruOptions() Options {
	return Options{
		Locale:               "ru",
		SubjectPrefix:        "[shirase]",
		BaseURL:              "https://media.example.com",
		IncludeAnnouncements: true,
		MaxTitles:            40,
		Now:                  time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}
}

func TestRenderGroupsByTitle(t *testing.T) {
	msg, err := Render([]News{
		news(1, tracker.KindEpisodesAired, "Демон", "Demon Slayer", 63, 64, 64),
		news(2, tracker.KindEpisodesAired, "Демон", "Demon Slayer", 63, 64, 64),
		news(3, tracker.KindSequelAnnounced, "Дзюдзюцу", "Jujutsu", 0, 0, 24),
	}, ruOptions())
	require.NoError(t, err)

	require.Len(t, msg.Groups, 2, "two events of one title must not make two groups")
	assert.Equal(t, []int64{1, 2, 3}, msg.IncludedIDs)
	assert.NotEmpty(t, msg.HTML)
	assert.NotEmpty(t, msg.Text)
}

func TestRenderFiltersAnnouncements(t *testing.T) {
	opts := ruOptions()
	opts.IncludeAnnouncements = false

	msg, err := Render([]News{
		news(1, tracker.KindSequelAnnounced, "Атака титанов", "AoT", 0, 0, 12),
		news(2, tracker.KindEpisodesAired, "Фрирен", "Frieren", 10, 12, 28),
	}, opts)
	require.NoError(t, err)

	require.Len(t, msg.Groups, 1)
	assert.Equal(t, "Фрирен", msg.Groups[0].LibraryName)
	assert.Equal(t, []int64{2}, msg.IncludedIDs)
}

func TestRenderLimitsTitlesAndReportsIncludedOnly(t *testing.T) {
	opts := ruOptions()
	opts.MaxTitles = 1

	msg, err := Render([]News{
		news(1, tracker.KindEpisodesAired, "Альфа", "A", 1, 2, 12),
		news(2, tracker.KindEpisodesAired, "Бета", "B", 1, 2, 12),
	}, opts)
	require.NoError(t, err)

	require.Len(t, msg.Groups, 1)
	assert.Equal(t, []int64{1}, msg.IncludedIDs, "deferred events must stay pending")
}

func TestRenderIsLocalised(t *testing.T) {
	data := []News{news(1, tracker.KindEpisodesAired, "Фрирен", "Frieren", 10, 12, 28)}

	ru, err := Render(data, ruOptions())
	require.NoError(t, err)
	assert.Contains(t, ru.HTML, "Новые эпизоды")
	assert.Contains(t, ru.Subject, "обновления библиотеки")
	assert.Contains(t, ru.Text, "== Фрирен ==")

	enOpts := ruOptions()
	enOpts.Locale = "en"
	en, err := Render(data, enOpts)
	require.NoError(t, err)
	assert.Contains(t, en.HTML, "New episodes")
	assert.Contains(t, en.Subject, "library updates")
}

func TestRenderRussianMonthInAnnouncement(t *testing.T) {
	n := news(1, tracker.KindSequelAnnounced, "Фрирен", "Frieren", 0, 0, 12)
	n.AirDate = time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC)

	msg, err := Render([]News{n}, ruOptions())
	require.NoError(t, err)
	assert.Contains(t, msg.Text, "октябрь 2027")
	assert.NotContains(t, msg.Text, "October")
}

func TestRenderEmptyIsAnError(t *testing.T) {
	_, err := Render(nil, ruOptions())
	require.Error(t, err)
}

func TestRenderIncludesLinksAndCover(t *testing.T) {
	msg, err := Render([]News{news(1, tracker.KindEpisodesAired, "demon", "Demon Slayer", 1, 2, 12)}, ruOptions())
	require.NoError(t, err)

	assert.Contains(t, msg.HTML, "https://img.example.com/demon.jpg")
	assert.Contains(t, msg.HTML, "https://anilist.co/anime/demon")
	assert.Contains(t, msg.HTML, "https://media.example.com/web/#/details?id=jf-demon")
	assert.Contains(t, msg.HTML, "Открыть в Jellyfin")
}

func TestRenderOmitsJellyfinLinkWithoutBaseURL(t *testing.T) {
	opts := ruOptions()
	opts.BaseURL = ""

	msg, err := Render([]News{news(1, tracker.KindEpisodesAired, "Демон", "Demon Slayer", 1, 2, 12)}, opts)
	require.NoError(t, err)
	assert.NotContains(t, msg.HTML, "Открыть в Jellyfin")
}

func TestRenderEscapesHTMLInNames(t *testing.T) {
	msg, err := Render([]News{news(1, tracker.KindEpisodesAired, "A & B <script>", "x", 1, 2, 12)}, ruOptions())
	require.NoError(t, err)

	assert.NotContains(t, msg.HTML, "<script>")
	assert.Contains(t, msg.HTML, "&lt;script&gt;")
}

func TestRenderFallbackToTitleName(t *testing.T) {
	n := news(1, tracker.KindEpisodesAired, "", "Frieren", 1, 2, 12)
	msg, err := Render([]News{n}, ruOptions())
	require.NoError(t, err)

	require.Len(t, msg.Groups, 1)
	assert.Equal(t, "Frieren", msg.Groups[0].LibraryName)
}

func TestSubjectHasPrefix(t *testing.T) {
	msg, err := Render([]News{news(1, tracker.KindEpisodesAired, "A", "a", 1, 2, 12)}, ruOptions())
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(msg.Subject, "[shirase]"), msg.Subject)
}

func TestPlural(t *testing.T) {
	assert.Equal(t, "1 тайтл", plural(1, "тайтл", "тайтла", "тайтлов"))
	assert.Equal(t, "2 тайтла", plural(2, "тайтл", "тайтла", "тайтлов"))
	assert.Equal(t, "5 тайтлов", plural(5, "тайтл", "тайтла", "тайтлов"))
	assert.Equal(t, "11 тайтлов", plural(11, "тайтл", "тайтла", "тайтлов"))
	assert.Equal(t, "21 тайтл", plural(21, "тайтл", "тайтла", "тайтлов"))
	assert.Equal(t, "1 title", plural(1, "title", "titles", "titles"))
}
