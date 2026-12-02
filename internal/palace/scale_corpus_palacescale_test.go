//go:build palacescale

package palace_test

// scale_corpus: the deterministic Pokedex-like corpus. Row i depends only on
// (seed, i), so the 1000-row database is a prefix of the 30000-row one, and
// every rerun at every commit builds the same text and the same vectors.

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"strings"
	"time"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/palace"
)

const scaleDims = 1024

var (
	scaleTypes = strings.Fields("Normal Fire Water Grass Electric Ice Fighting Poison Ground Flying Psychic Bug Rock Ghost Dragon Dark Steel Fairy")
	scaleHeads = strings.Fields("Bulba Char Squir Pika Jiggly Zub Odd Psy Mach Geo Pony Slow Magne Dod Grim Shell Gast Drow Krab Volt Exeg Cubo " +
		"Hitmon Lick Koff Rhy Tang Kang Hors Gold Star Scy Jyn Elec Pin Tau Lap Eev Pory Oma Kab Aero Snor Artic Zap Molt " +
		"Drati Chiko Cynda Toto Sent Hoot Ledy Spin Chin Togep Nat Mar Sud Hop Aip Sunk Yan Woop Murk Mis Wob Gira Pine " +
		"Dun Gli Snub Qwil Shuck Hera Snea Teddi Slug Swin Cors Rem Deli Mant Skar Houn Phan Stan Smear Tyro Smooch Mil")
	scaleMids  = []string{"", "", "", "o", "a", "i", "ra", "lo", "zu", "mi"}
	scaleTails = strings.Fields("saur mander tle chu puff bat duck choke dude ta bro mite rio mer der ly zee by rode cute bone lee " +
		"tung horn gela khan sea deen mie ther nx buzz mar sir ros karp ras to gon nyte tops dactyl lax no dos res nite ew " +
		"rita quil dile ret thar dee rak ion beat ova tu eep flora ponge jet ark agus tri kle bull fish ace sel ring piq ina")
	scaleColors    = strings.Fields("crimson azure amber jade ivory charcoal violet golden silver teal scarlet ochre cobalt pearl")
	scaleParts     = strings.Fields("wings fins horns claws scales feathers tails antennae shells petals fangs whiskers spines")
	scaleHabitats  = []string{"dense forests", "volcanic caves", "coastal cliffs", "frozen tundra", "tall grass", "ancient ruins", "deep lakes", "city sewers", "mountain peaks", "desert dunes", "power plants", "misty marshes"}
	scaleMoves     = strings.Fields("Tackle Ember Bubble VineWhip Thunderbolt IceBeam KarateChop PoisonSting Earthquake Gust Psybeam BugBite RockSlide ShadowBall DragonRage Bite IronTail Moonblast Surf Flamethrower SolarBeam Hyperbeam Protect Rest Swift")
	scaleAbilities = strings.Fields("Overgrow Blaze Torrent Static Levitate Intimidate Pressure Synchronize ShedSkin SwiftSwim Chlorophyll Sturdy Keen-Eye Guts Insomnia Adaptability Multiscale Regenerator")
	scaleGames     = []string{"Red", "Blue", "Yellow", "Gold", "Silver", "Crystal", "Ruby", "Sapphire", "Diamond", "Pearl", "Black", "White", "X", "Y", "Sun", "Moon", "Sword", "Shield", "Scarlet", "Violet"}
	scaleCategory  = strings.Fields("Seed Lizard Tiny-Turtle Mouse Balloon Bat Weed Poison-Moth Superpower Rock Fire-Horse Hermit Magnet Bird Sludge Bivalve Gas Hypnosis River-Crab Ball")
	scaleBiology   = []string{
		"%s has %s %s and %s %s.", "It lives in %s and hunts at dusk near %s.", "The %s on its back glow %s when it is excited.",
		"Trainers report that %s rarely leaves %s unless provoked.", "Its %s %s are prized by collectors, which has made it rare in %s.",
		"When threatened, %s raises its %s and releases a %s mist.", "Groups of %s migrate between %s and %s every spring.",
	}
	scaleBase = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
)

// scaleEntry is one generated row plus the words the harness asks about it.
type scaleEntry struct {
	Row                 palace.ScaleRow
	Name, Type, Habitat string
}

func scalePick(r *rand.Rand, list []string) string { return list[r.IntN(len(list))] }

func scaleName(r *rand.Rand) string {
	return scalePick(r, scaleHeads) + scalePick(r, scaleMids) + scalePick(r, scaleTails)
}

// scaleRow builds row i: ~1-2 KB of Bulbapedia-like text and its vector.
func scaleRow(seed uint64, i int) scaleEntry {
	r := rand.New(rand.NewPCG(seed, uint64(i)+1))
	name, from, into := scaleName(r), scaleName(r), scaleName(r)
	t1, t2 := scalePick(r, scaleTypes), scalePick(r, scaleTypes)
	gen := 1 + r.IntN(9)
	category, habitat := scalePick(r, scaleCategory), scalePick(r, scaleHabitats)
	a1, a2, hidden := scalePick(r, scaleAbilities), scalePick(r, scaleAbilities), scalePick(r, scaleAbilities)
	subject := fmt.Sprintf("%s (#%05d) - %s/%s-type %s Pokemon, Generation %d", name, i, t1, t2, category, gen)
	var b strings.Builder
	fmt.Fprintf(&b, "%s is a dual-type %s/%s Pokemon introduced in Generation %d (National Dex #%05d). It is known as the %s Pokemon. ", name, t1, t2, gen, i, category)
	fmt.Fprintf(&b, "It evolves from %s starting at level %d and evolves into %s when exposed to a %s Stone.\n", from, 10+r.IntN(40), into, scalePick(r, scaleTypes))
	b.WriteString("Biology: ")
	for range 2 + r.IntN(3) {
		b.WriteString(scaleSentence(r, name, habitat) + " ")
	}
	fmt.Fprintf(&b, "\nAbilities: %s or %s. Hidden Ability: %s.\n", a1, a2, hidden)
	hp, at, de, sa, sd, sp := 20+r.IntN(130), 20+r.IntN(130), 20+r.IntN(130), 20+r.IntN(130), 20+r.IntN(130), 20+r.IntN(130)
	fmt.Fprintf(&b, "Base stats: HP %d, Attack %d, Defense %d, Sp. Atk %d, Sp. Def %d, Speed %d; total %d.\n", hp, at, de, sa, sd, sp, hp+at+de+sa+sd+sp)
	fmt.Fprintf(&b, "Type effectiveness: weak to %s and %s; resists %s.\nPokedex entries:\n", scalePick(r, scaleTypes), scalePick(r, scaleTypes), scalePick(r, scaleTypes))
	target := 1000 + r.IntN(1000)
	for b.Len() < target-200 {
		fmt.Fprintf(&b, "%s: %s\n", scalePick(r, scaleGames), scaleSentence(r, name, habitat))
	}
	b.WriteString("Notable moves: ")
	for j := range 8 + r.IntN(9) {
		if j > 0 {
			b.WriteString(", ")
		}
		b.WriteString(scalePick(r, scaleMoves))
	}
	fmt.Fprintf(&b, ".\nLocations: Route %d, %s.", 1+r.IntN(230), habitat)
	content := b.String()
	keywords := []string{name, t1, t2, fmt.Sprintf("Generation %d", gen), a1, a2, category + " Pokemon"}
	tags := []string{"pokedex", "bulbapedia", fmt.Sprintf("gen-%d", gen)}
	row := palace.ScaleRow{MemoryType: "pokemon", Subject: subject, Content: content, Keywords: keywords, Tags: tags,
		Vector: scaleVector(subject + "\n" + content), At: scaleBase.Add(time.Duration(i) * time.Minute)}
	return scaleEntry{Row: row, Name: name, Type: t1, Habitat: habitat}
}

func scaleSentence(r *rand.Rand, name, habitat string) string {
	template := scalePick(r, scaleBiology)
	args := make([]any, 0, strings.Count(template, "%s"))
	for k := range strings.Count(template, "%s") {
		switch {
		case k == 0 && strings.HasPrefix(template, "%s"):
			args = append(args, name)
		case k%3 == 0:
			args = append(args, habitat)
		case k%3 == 1:
			args = append(args, scalePick(r, scaleColors))
		default:
			args = append(args, scalePick(r, scaleParts))
		}
	}
	return fmt.Sprintf(template, args...)
}

// scaleVector is the fake embedder's model: hashed bag of words plus dense
// seeded noise, L2-normalized. Texts that share words point the same way, and
// every dimension is nonzero, as a real embedding's are, so the gob bytes per
// vector match a real model's. The seed rows store exactly what the fake
// embedder returns for subject+"\n"+content, the product's embedding input.
func scaleVector(text string) []float32 {
	v := make([]float64, scaleDims)
	h := fnv.New64a()
	for _, token := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		h.Reset()
		_, _ = h.Write([]byte(token))
		x := h.Sum64()
		if x>>63 == 1 {
			v[x%scaleDims]--
		} else {
			v[x%scaleDims]++
		}
	}
	h.Reset()
	_, _ = h.Write([]byte(text))
	noise := rand.New(rand.NewPCG(h.Sum64(), 0x9e3779b97f4a7c15))
	var norm float64
	for i := range v {
		v[i] += 0.25 * noise.NormFloat64()
		norm += v[i] * v[i]
	}
	norm = math.Sqrt(norm)
	out := make([]float32, scaleDims)
	for i := range v {
		out[i] = float32(v[i] / norm)
	}
	return out
}

// scaleQuery is rep's question about a seeded row, and the turn before it.
func scaleQuery(seed uint64, n, rep int) (query, previousUser, previousAssistant string) {
	e := scaleRow(seed, 2+(rep*7919+13)%(n-2))
	p := scaleRow(seed, 2+(rep*104729+71)%(n-2))
	switch rep % 3 {
	case 0:
		query = fmt.Sprintf("What does %s evolve into, and which abilities can it have?", e.Name)
	case 1:
		query = fmt.Sprintf("Which %s-type Pokemon live in %s?", e.Type, e.Habitat)
	default:
		query = fmt.Sprintf("Compare %s's base stats with other %s types", e.Name, e.Type)
	}
	previousUser = fmt.Sprintf("Tell me about %s and where to find it.", p.Name)
	previousAssistant = fmt.Sprintf("%s is a %s-type Pokemon found in %s. Want its moves or its evolution line next?", p.Name, p.Type, p.Habitat)
	return query, previousUser, previousAssistant
}
