// Stopword filter for the AUTOMATIC whiff's lexical admission only
// (gormlin_bugs:54, live on 0.1.205: rule=multi_term admitted
// matched_terms=[it,you,i,the,after,on,tell,not], so any sentence passed).
// Explicit palace recall never calls this; its BM25F gate is unchanged.
package palace

import "unicode/utf8"

// whiffMinTermRunes is the shortest term that can count: 1-2 rune tokens
// ("it", "i", "on", "a") are dropped whether or not they are listed below.
const whiffMinTermRunes = 3

// whiffStopwords is the one standard English stopword set: articles, pronouns,
// auxiliaries, prepositions, conjunctions and common adverbs. Terms arrive
// lowercased from TokenizeFieldStats.
var whiffStopwords = func() map[string]struct{} {
	set := make(map[string]struct{})
	for _, word := range []string{
		"the", "and", "but", "nor", "for", "yet", "that", "this", "these", "those", "than", "then",
		"you", "your", "yours", "she", "her", "hers", "him", "his", "its", "our", "ours", "they",
		"them", "their", "theirs", "who", "whom", "whose", "which", "what", "mine", "myself",
		"yourself", "himself", "herself", "itself", "themselves", "ourselves", "one", "any", "all",
		"are", "was", "were", "been", "being", "have", "has", "had", "having", "does", "did", "doing",
		"done", "can", "could", "will", "would", "shall", "should", "may", "might", "must", "let",
		"with", "without", "about", "above", "across", "after", "against", "along", "among", "around",
		"before", "behind", "below", "beneath", "beside", "between", "beyond", "down", "during",
		"from", "inside", "into", "like", "near", "off", "onto", "out", "outside", "over", "past",
		"since", "through", "throughout", "till", "toward", "towards", "under", "until", "upon",
		"within", "also", "just", "not", "very", "too", "only", "even", "still", "already", "again",
		"always", "never", "ever", "quite", "rather", "really", "much", "more", "most", "less",
		"some", "such", "same", "other", "own", "both", "each", "few", "many", "how", "why", "when",
		"where", "here", "there", "now", "because", "while", "whether", "though", "although",
		"unless", "once", "else", "get", "got", "tell", "say", "said", "make", "made",
		"going", "want", "need", "thing", "things", "yes", "okay", "please", "thanks", "thank",
	} {
		set[word] = struct{}{}
	}
	return set
}()

// WhiffMeaningfulTerm reports whether one lowercased word can carry meaning:
// at least whiffMinTermRunes runes and not a stopword. Lexical admission and
// the chat's topic habituation (palacecontext) use this one rule.
func WhiffMeaningfulTerm(word string) bool {
	_, stop := whiffStopwords[word]
	return !stop && utf8.RuneCountInString(word) >= whiffMinTermRunes
}

// whiffMeaningfulTerms drops stopwords and 1-2 rune tokens from a matched-term
// list, keeping order, and reports how many it dropped.
func whiffMeaningfulTerms(terms []string) (kept []string, dropped int) {
	for _, term := range terms {
		if _, stop := whiffStopwords[term]; stop || utf8.RuneCountInString(term) < whiffMinTermRunes {
			dropped++
			continue
		}
		kept = append(kept, term)
	}
	return kept, dropped
}
