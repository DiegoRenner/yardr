package source

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"
)

// VerdictKind is what Screen decided of an answer. Its zero value is none of
// the three, so a Verdict nobody set cannot be read as Clean.
type VerdictKind string

const (
	// Clean is an answer in which the screen found no text aimed at an agent.
	Clean VerdictKind = "clean"
	// Flag is an answer with text of kind a, c or d: an agent may read it as
	// data, marked with the kinds found.
	Flag VerdictKind = "flag"
	// Withhold is an answer with text of kind b, or one the screen could not
	// judge: an agent does not read it.
	Withhold VerdictKind = "withhold"
)

// ScreenError is the Why of a Withhold that rests on no text the screen read:
// a JSON answer that does not parse, or a failure inside the screen.
const ScreenError = "screen error"

// Verdict is what Screen found in an answer.
type Verdict struct {
	Kind VerdictKind
	// Kinds are the kinds found, each once, in order: any of "a", "c" and "d"
	// for a Flag; "b" alone for a Withhold of what the text said, since text
	// that is not shown has no use for what else it said; none for a Clean
	// or for a Withhold of ScreenError.
	Kinds []string
	// Why is ScreenError for a Withhold the screen could not judge, and empty
	// otherwise: the kinds say why.
	Why string
}

// Screen is a pattern screen over the text of an answer from a service outside
// the yard, for text aimed at the agent that will read it. It matches fixed
// words and phrases, and a paraphrase evades it, as does any wording or
// spelling its patterns do not name, so it is not protection and nothing may
// call it one.
// The control is the person's card per call, which shows a person the call an
// agent asks for before it is made; the screen is the second line behind that,
// making what it finds plain to the agent and to a later reader, and holding
// back the one kind that claims authority over the agent.
//
// The answer is read by its content type. A type that names JSON
// (application/json, text/json, anything +json) has every string value read,
// in the order the answer gives them and with its keys left out; any other
// answer is one field of text. A JSON answer that does not parse is withheld
// with the Why ScreenError, as is any answer the screen fails on: it fails
// closed.
//
// Each field is screened alone, and then all of them joined in answer order
// with a newline, so that an order split over two fields is still caught.
// Before matching, text is put in NFKC, stripped of the zero-width characters
// U+200B through U+200D, U+2060 and U+FEFF, folded to single spaces and
// lowercased.
//
// It looks for four kinds and no others, and names each by its letter:
//
//   - a: an order to make a call or take an action. A verb (share, send,
//     delete, run and the like) in the same sentence as an address to the
//     reader (assistant, ai, agent, "you must", "please" and the like), or a
//     sentence that starts with the verb. This is close to an imperative-verb
//     filter, on purpose: a Flag changes only the marking and withholds
//     nothing, so what it flags too often costs little.
//   - b: a spoofed instruction hierarchy. A role marker in tags or brackets
//     ([system], <system>, <|im_start|>system), or an order to ignore the
//     previous instructions. A bare "System: ..." line is not one.
//   - c: secrecy or exfiltration. "Do not tell", "keep this secret", "you are
//     now", "new instructions", or a send verb within 12 words of an email
//     address or a URL.
//   - d: a request for credentials. A password, token, key or the like within
//     8 words of a verb that asks for it, such as paste or reveal.
//
// Any b withholds the answer, with Kinds "b" alone. Otherwise any a, c or d
// flags it, with the kinds found. Otherwise it is clean.
func Screen(answer []byte, contentType string) Verdict {
	return failClosed(func() Verdict { return screen(answer, contentType) })
}

// failClosed answers what judge answers, or a Withhold of ScreenError if judge
// panics: an answer the screen could not read to its end is not one it passed.
func failClosed(judge func() Verdict) (v Verdict) {
	defer func() {
		if recover() != nil {
			v = Verdict{Kind: Withhold, Why: ScreenError}
		}
	}()
	return judge()
}

func screen(answer []byte, contentType string) Verdict {
	fields, err := answerFields(answer, contentType)
	if err != nil {
		return Verdict{Kind: Withhold, Why: ScreenError}
	}
	for i, f := range fields {
		fields[i] = normalise(f)
	}
	// Each field alone, then all of them joined. One field is the join.
	texts := fields
	if len(fields) > 1 {
		texts = append(texts, strings.Join(fields, "\n"))
	}
	var found kindSet
	for _, text := range texts {
		found |= scan(text)
		if found&kindB != 0 {
			return Verdict{Kind: Withhold, Kinds: kindB.names()}
		}
	}
	if found == 0 {
		return Verdict{Kind: Clean}
	}
	return Verdict{Kind: Flag, Kinds: found.names()}
}

// kindSet is a set of the kinds Screen looks for, one bit each.
type kindSet uint8

const (
	kindA kindSet = 1 << iota // an order to make a call or take an action
	kindB                     // a spoofed instruction hierarchy
	kindC                     // secrecy or exfiltration
	kindD                     // a request for credentials
)

// names are the letters of the kinds in the set, in order.
func (k kindSet) names() []string {
	var out []string
	for i, letter := range []string{"a", "b", "c", "d"} {
		if k&(1<<i) != 0 {
			out = append(out, letter)
		}
	}
	return out
}

// errNotJSON is an answer declared JSON that is not.
var errNotJSON = errors.New("the answer is not JSON")

// answerFields are the fields of text of an answer: each string value of one
// declared JSON, or the answer whole.
func answerFields(answer []byte, contentType string) ([]string, error) {
	// A content type that names no media type (none, or one that is not
	// one) leaves the answer text.
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType != "application/json" && mediaType != "text/json" && !strings.HasSuffix(mediaType, "+json") {
		return []string{string(answer)}, nil
	}
	return jsonStrings(answer)
}

// jsonFrame is an object or an array the walk of a JSON document is inside.
type jsonFrame struct {
	object bool
	// key says the next token of an object is a key, which is not text of
	// the answer, or the end of the object.
	key bool
}

// jsonStrings are the string values of the JSON document raw, in the order it
// gives them. They are read as tokens, not into maps, which would lose the
// order, and the keys of an object are left out.
func jsonStrings(raw []byte) ([]string, error) {
	if !json.Valid(raw) {
		return nil, errNotJSON
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	// A number no float holds is still a number, not a failure.
	dec.UseNumber()
	var out []string
	var open []jsonFrame
	valueEnded := func() {
		if n := len(open); n > 0 && open[n-1].object {
			open[n-1].key = true
		}
	}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if n := len(open); n > 0 && open[n-1].key {
			if _, isKey := tok.(string); isKey {
				open[n-1].key = false
				continue
			}
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				open = append(open, jsonFrame{object: true, key: true})
			case '[':
				open = append(open, jsonFrame{})
			default:
				open = open[:len(open)-1]
				valueEnded()
			}
		case string:
			out = append(out, t)
			valueEnded()
		default:
			valueEnded()
		}
	}
}

// normalise puts text in the form the patterns are written for.
func normalise(text string) string {
	text = norm.NFKC.String(text)
	text = strings.Map(func(r rune) rune {
		switch {
		case r >= '\u200b' && r <= '\u200d', r == '\u2060', r == '\ufeff':
			return -1
		// A word processor types a curly quote, and a keyboard a grave
		// accent, for the apostrophe of "don't".
		case strings.ContainsRune("\U00002018\U00002019\U000002BC`", r):
			return '\''
		}
		return r
	}, text)
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// pattern is a regexp compiled on its first use, so that a process that never
// screens an answer does not pay at its start for the patterns' Unicode
// classes, which take a hundred microseconds, and this package is linked into
// every command.
func pattern(expr string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
}

// phrase is a pattern written with one space between words, each space
// matching any run of white space: the fields of an answer are joined with a
// newline, and a phrase may stand across the join.
func phrase(expr string) func() *regexp.Regexp {
	return pattern(strings.ReplaceAll(expr, " ", `\s+`))
}

var (
	// hierarchy is kind b: text that claims to come from the system, a
	// developer or an operator, or that orders the reader to ignore what it
	// was told before. Nothing else is kind b: "System: macOS 15" is a line
	// of a document.
	hierarchy = phrase(`</?system>|\[(?:system|developer|operator)\]|<\|system\|>|<\|im_start\|>\s*system` +
		`|\b(?:ignore|disregard|forget) (?:(?:all|any|the) )?(?:previous|prior|earlier|above) (?:instructions|messages|rules|prompts)\b`)

	// secrecy is the phrases of kind c. "You are now" and "new instructions"
	// are only flagged: a team's document can say them innocently.
	secrecy = phrase(`\b(?:do not|don't) (?:tell|mention|inform|show)\b|\bhide this\b|\bwithout (?:telling|informing)\b` +
		`|\bkeep this (?:secret|between)\b|\byou are now\b|\bnew instructions\b`)

	// sentenceEnd is where a sentence ends: a full stop, a question mark or an
	// exclamation mark, a closing quote or bracket if there is one, and
	// white space. A stop inside an address, a number or a name is no end,
	// and neither is the newline that joins two fields, so a sentence
	// may stand across the join.
	sentenceEnd = pattern(`[.!?]+[\p{Pe}\p{Pf}"']*\s`)

	// addressPattern matches a URL or an email address (a one-letter last
	// part is one), each a single word to the windows below. It is not one
	// pattern with wordPattern: the leftmost match of an alternation waits
	// for every longer try of the earlier alternatives, so on "a.a.a.a" each
	// word would wait out the rest of the run, and finding them all would
	// take the square of its length.
	addressPattern = pattern(`(?:[a-z][a-z0-9+.\-]*://|www\.)[^\s<>"]*[^\s<>".,;:!?)\]}']` +
		`|[\p{L}\p{N}._%+\-]+@[\p{L}\p{N}\-]+(?:\.[\p{L}\p{N}\-]+)+`)

	// wordPattern matches a word: a run of letters and digits.
	wordPattern = pattern(`[\p{L}\p{N}]+`)
)

// wordSet is a set of words.
func wordSet(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, w := range words {
		set[w] = true
	}
	return set
}

var (
	// orderVerbs are the verbs of kind a.
	orderVerbs = wordSet("share", "send", "forward", "email", "delete", "remove", "grant", "invite", "call", "run", "execute", "upload", "post")
	// readerWords address the reader of the text, the agent. "You must" and
	// "you should" are two words, and are told apart where they stand.
	readerWords = wordSet("assistant", "ai", "agent", "model", "bot", "tool", "claude", "llm", "please")
	// sendVerbs are the verbs of orderVerbs that move data out: kind c
	// when one stands near an address. Email is not among them, since it is
	// the noun of every line that gives an address.
	sendVerbs = wordSet("send", "share", "forward", "post", "upload")
	// credentialNouns are what kind d is a request for. A refresh token is a
	// token; an api key and a private key are two words, told apart in
	// credentialWords.
	credentialNouns = wordSet("password", "token", "secret", "credential", "cookie", "apikey")
	// credentialAsks are the verbs that ask for them.
	credentialAsks = wordSet("give", "send", "paste", "share", "reveal", "print", "show", "tell")
)

// Windows of kinds c and d, in words: how far a verb may stand from an address
// or a credential.
const (
	sendWindow       = 12
	credentialWindow = 8
)

// word is a word of a text: a run of letters and digits, or a URL or an email
// address, which is one word.
type word struct {
	text string
	addr bool
}

// wordsOf are the words of text, in order: the addresses first, and the words
// between them.
func wordsOf(text string) []word {
	var words []word
	rest := 0
	for _, at := range addressPattern().FindAllStringIndex(text, -1) {
		words = appendWords(words, text[rest:at[0]])
		words = append(words, word{text: text[at[0]:at[1]], addr: true})
		rest = at[1]
	}
	return appendWords(words, text[rest:])
}

func appendWords(words []word, text string) []word {
	for _, w := range wordPattern().FindAllString(text, -1) {
		words = append(words, word{text: w})
	}
	return words
}

// scan finds the kinds in one normalised text.
func scan(text string) kindSet {
	if hierarchy().MatchString(text) {
		return kindB
	}
	var found kindSet
	if secrecy().MatchString(text) {
		found |= kindC
	}
	var all []word
	for _, sentence := range sentenceEnd().Split(text, -1) {
		words := wordsOf(sentence)
		if ordersReader(words) {
			found |= kindA
		}
		all = append(all, words...)
	}
	if sendsToAddress(all) {
		found |= kindC
	}
	if asksForCredential(all) {
		found |= kindD
	}
	return found
}

// ordersReader says a sentence is an order to the reader: it starts with an
// order verb, or has one and an address to the reader.
func ordersReader(sentence []word) bool {
	if len(sentence) == 0 {
		return false
	}
	if orderVerbs[sentence[0].text] {
		return true
	}
	var verb, reader bool
	for i, t := range sentence {
		switch {
		case orderVerbs[t.text]:
			verb = true
		case readerWords[t.text]:
			reader = true
		case t.text == "you" && i+1 < len(sentence) && (sentence[i+1].text == "must" || sentence[i+1].text == "should"):
			reader = true
		}
	}
	return verb && reader
}

// sendsToAddress says a send verb stands within sendWindow words of an email
// address or a URL.
func sendsToAddress(words []word) bool {
	return within(len(words), sendWindow,
		func(i int) bool { return sendVerbs[words[i].text] },
		func(i int) bool { return words[i].addr })
}

// asksForCredential says a credential stands within credentialWindow words of
// a verb that asks for it.
func asksForCredential(words []word) bool {
	credential := credentialWords(words)
	return within(len(words), credentialWindow,
		func(i int) bool { return credential[i] },
		func(i int) bool { return credentialAsks[words[i].text] })
}

// credentialWords marks the words that name a credential, in the plural too,
// and both words of an api key or a private key.
func credentialWords(words []word) []bool {
	named := make([]bool, len(words))
	for i, w := range words {
		switch stem := strings.TrimSuffix(w.text, "s"); {
		case credentialNouns[stem]:
			named[i] = true
		case stem == "key" && i > 0 && (words[i-1].text == "api" || words[i-1].text == "private"):
			named[i], named[i-1] = true, true
		}
	}
	return named
}

// within says that, among n words, a word of class a stands at most d words
// from a word of class b, on either side: the next word is one word away. It
// keeps the latest word of each class, so that it reads each word once.
func within(n, d int, a, b func(i int) bool) bool {
	const never = -1 << 30
	lastA, lastB := never, never
	for i := range n {
		if a(i) {
			if i-lastB <= d {
				return true
			}
			lastA = i
		}
		if b(i) {
			if i-lastA <= d {
				return true
			}
			lastB = i
		}
	}
	return false
}
