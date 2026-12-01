// Package digest renders one email from stored events and hands it to a mailer.
//
// Rendering is pure: it takes plain structs and returns the subject, the HTML and
// the plain text. Sending lives in mailer.go, so the layout can be tested without
// a server.
package digest

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"sort"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/Mimic890/shirase/internal/tracker"
)

//go:embed templates/email.html.tmpl
var htmlSource string

//go:embed templates/email.txt.tmpl
var textSource string

var (
	htmlTemplate = template.Must(template.New("email").Parse(htmlSource))
	textTemplate = texttemplate.Must(texttemplate.New("email").Parse(textSource))
)

// News is one event, already freed from storage concerns.
type News struct {
	EventID     int64
	Kind        string
	LibraryID   string
	LibraryName string // the name in the library, grouped by this
	TitleName   string // the AniList name, used when the library name is empty
	SeasonIndex int
	Owned       int
	Aired       int
	Total       int
	AirDate     time.Time
	CoverURL    string
	SiteURL     string
}

// Options shapes one email.
type Options struct {
	Locale               string
	SubjectPrefix        string
	BaseURL              string
	IncludeAnnouncements bool
	MaxTitles            int
	Now                  time.Time
}

// Item is one line inside a title.
type Item struct {
	EventID  int64
	Badge    string
	Headline string
	Detail   string
	Line     string // plain-text rendering of the same item
}

// Group is one title with its news.
type Group struct {
	LibraryName string
	AniListURL  string
	JellyfinURL string
	CoverURL    string
	Items       []Item
}

// Message is a rendered email, ready to send.
type Message struct {
	Subject     string
	Heading     string
	Summary     string
	Preheader   string
	Footer      string
	OpenLabel   string
	Lang        string
	GeneratedAt string
	Groups      []Group
	IncludedIDs []int64
	HTML        string
	Text        string
}

// Render builds the email. Groups beyond MaxTitles are left out and their event
// ids are not reported as included, so the sender leaves them pending.
func Render(news []News, opts Options) (Message, error) {
	if opts.MaxTitles <= 0 {
		opts.MaxTitles = 40
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}

	l, ok := localeStrings[opts.Locale]
	if !ok {
		l = localeStrings["en"]
	}

	byTitle := make(map[string]*Group, len(news))
	order := make([]string, 0, len(news))

	for _, n := range news {
		if !opts.IncludeAnnouncements && n.Kind == tracker.KindSequelAnnounced {
			continue
		}

		name := n.LibraryName
		if name == "" {
			name = n.TitleName
		}
		if name == "" {
			name = fmt.Sprintf("#%d", n.SeasonIndex)
		}

		group, ok := byTitle[name]
		if !ok {
			group = &Group{
				LibraryName: name,
				AniListURL:  n.SiteURL,
				CoverURL:    n.CoverURL,
				JellyfinURL: jellyfinURL(opts.BaseURL, n.LibraryID),
			}
			byTitle[name] = group
			order = append(order, name)
		}
		if group.CoverURL == "" {
			group.CoverURL = n.CoverURL
		}
		group.Items = append(group.Items, Item{
			EventID:  n.EventID,
			Badge:    l.badge(n.SeasonIndex),
			Headline: l.headline(n),
			Detail:   l.detail(n),
			Line:     l.line(n),
		})
	}

	sort.Strings(order)
	if len(order) > opts.MaxTitles {
		order = order[:opts.MaxTitles]
	}

	msg := Message{
		Lang:        l.lang,
		OpenLabel:   l.openInJellyfin,
		Footer:      l.footer,
		GeneratedAt: opts.Now.Format("2006-01-02 15:04"),
	}

	var events int
	for _, name := range order {
		group := byTitle[name]
		msg.Groups = append(msg.Groups, *group)
		for _, item := range group.Items {
			msg.IncludedIDs = append(msg.IncludedIDs, item.EventID)
			events++
		}
	}

	msg.Heading = l.heading(len(msg.Groups), events)
	msg.Summary = l.summary(msg.Groups)
	msg.Preheader = l.preheader(msg.Groups)
	msg.Subject = strings.TrimSpace(strings.Join([]string{opts.SubjectPrefix, l.subject(len(msg.Groups))}, " "))
	if events == 0 {
		return Message{}, fmt.Errorf("digest: nothing to render")
	}

	var html bytes.Buffer
	if err := htmlTemplate.Execute(&html, msg); err != nil {
		return Message{}, fmt.Errorf("digest: render html: %w", err)
	}

	var text bytes.Buffer
	if err := textTemplate.Execute(&text, msg); err != nil {
		return Message{}, fmt.Errorf("digest: render text: %w", err)
	}

	return Message{
		Subject:     msg.Subject,
		Heading:     msg.Heading,
		Summary:     msg.Summary,
		Preheader:   msg.Preheader,
		Footer:      msg.Footer,
		OpenLabel:   msg.OpenLabel,
		Lang:        msg.Lang,
		GeneratedAt: msg.GeneratedAt,
		Groups:      msg.Groups,
		IncludedIDs: msg.IncludedIDs,
		HTML:        html.String(),
		Text:        text.String(),
	}, nil
}

// jellyfinURL points at the item detail page when a base url is configured.
func jellyfinURL(base, id string) string {
	if base == "" || id == "" {
		return ""
	}
	return fmt.Sprintf("%s/web/#/details?id=%s", strings.TrimRight(base, "/"), id)
}

// locale is the set of human strings for one language.
type locale struct {
	lang            string
	openInJellyfin  string
	footer          string
	seasonBadge     func(int) string
	headlines       map[string]string
	announcedNoDate string
	announcedDate   string
	episodes        string
	premiere        string
	wholeSeason     string
	titleCount      func(titles, events int) string
	subject         func(titles int) string
	summaryPrefix   string
	preheaderText   string
	formatMonth     func(time.Time) string
}

var localeStrings = map[string]locale{
	"ru": {
		lang:            "ru",
		openInJellyfin:  "Открыть в Jellyfin",
		footer:          "Письмо от shirase. Настройки частоты и адрес получателя меняются в конфиге.",
		announcedNoDate: "Дата пока неизвестна",
		announcedDate:   "Ожидается %s",
		episodes:        "Вышло %d из %d, в библиотеке %d",
		premiere:        "Вышел 1 эпизод",
		wholeSeason:     "%d эпизодов",
		seasonBadge:     func(season int) string { return fmt.Sprintf("сезон %d", season) },
		headlines: map[string]string{
			tracker.KindEpisodesAired:   "Новые эпизоды",
			tracker.KindSequelPremiere:  "Начался новый сезон",
			tracker.KindSequelAired:     "Сезон вышел полностью",
			tracker.KindSequelAnnounced: "Анонсирован новый сезон",
		},
		titleCount: func(titles, events int) string {
			return plural(titles, "тайтл", "тайтла", "тайтлов") + ", " +
				plural(events, "обновление", "обновления", "обновлений")
		},
		subject: func(titles int) string {
			return "обновления библиотеки: " + plural(titles, "тайтл", "тайтла", "тайтлов")
		},
		summaryPrefix: "Новое в вашей библиотеке",
		preheaderText: "Есть новое по вашим тайтлам",
		formatMonth:   ruMonth,
	},
	"en": {
		lang:            "en",
		openInJellyfin:  "Open in Jellyfin",
		footer:          "Sent by shirase. Frequency and recipients live in the config.",
		announcedNoDate: "No date announced yet",
		announcedDate:   "Expected %s",
		episodes:        "%d of %d aired, %d in the library",
		premiere:        "The first episode aired",
		wholeSeason:     "%d episodes",
		seasonBadge:     func(season int) string { return fmt.Sprintf("season %d", season) },
		headlines: map[string]string{
			tracker.KindEpisodesAired:   "New episodes",
			tracker.KindSequelPremiere:  "A new season started",
			tracker.KindSequelAired:     "The season finished airing",
			tracker.KindSequelAnnounced: "A new season was announced",
		},
		titleCount: func(titles, events int) string {
			return plural(titles, "title", "titles", "titles") + ", " +
				plural(events, "update", "updates", "updates")
		},
		subject: func(titles int) string {
			return "library updates: " + plural(titles, "title", "titles", "titles")
		},
		summaryPrefix: "New in your library",
		preheaderText: "There is something new for your titles",
		formatMonth:   enMonth,
	},
}

func (l locale) badge(season int) string {
	if season < 1 {
		season = 1
	}
	return l.seasonBadge(season)
}

func (l locale) headline(n News) string {
	if h, ok := l.headlines[n.Kind]; ok {
		return h
	}
	return n.Kind
}

func (l locale) detail(n News) string {
	switch n.Kind {
	case tracker.KindEpisodesAired:
		return fmt.Sprintf(l.episodes, n.Aired, n.Total, n.Owned)
	case tracker.KindSequelPremiere:
		return l.premiere
	case tracker.KindSequelAired:
		return fmt.Sprintf(l.wholeSeason, n.Aired)
	case tracker.KindSequelAnnounced:
		if n.AirDate.IsZero() {
			return l.announcedNoDate
		}
		return fmt.Sprintf(l.announcedDate, l.formatMonth(n.AirDate))
	}
	return ""
}

// line is the plain-text form of one item.
func (l locale) line(n News) string {
	detail := l.detail(n)
	if detail == "" {
		return l.headline(n)
	}
	return l.headline(n) + ": " + detail
}

func (l locale) heading(titles, events int) string {
	if titles == 0 {
		return l.summaryPrefix
	}
	return l.summaryPrefix + " - " + l.titleCount(titles, events)
}

func (l locale) summary(groups []Group) string {
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.LibraryName)
	}
	if len(names) > 3 {
		names = append(names[:3], "…")
	}
	return strings.Join(names, ", ")
}

func (l locale) preheader(groups []Group) string {
	if len(groups) == 0 {
		return l.preheaderText
	}
	return groups[0].LibraryName
}

// ruMonth renders "октябрь 2027". Time package only knows English month names,
// and an email written in Russian should not contain "October".
func ruMonth(t time.Time) string {
	months := [...]string{
		"январь", "февраль", "март", "апрель", "май", "июнь",
		"июль", "август", "сентябрь", "октябрь", "ноябрь", "декабрь",
	}
	return fmt.Sprintf("%s %d", months[int(t.Month())-1], t.Year())
}

func enMonth(t time.Time) string {
	return t.Format("January 2006")
}

// plural picks the Russian plural form, and ignores the distinction in English.
func plural(n int, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	if n%100 >= 11 && n%100 <= 14 {
		return fmt.Sprintf("%d %s", n, many)
	}
	switch n % 10 {
	case 1:
		return fmt.Sprintf("%d %s", n, one)
	case 2, 3, 4:
		return fmt.Sprintf("%d %s", n, few)
	default:
		return fmt.Sprintf("%d %s", n, many)
	}
}
