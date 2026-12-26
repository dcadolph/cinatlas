package ddd

import "strings"

// Topic is one content trigger offered as a hard veto.
type Topic struct {
	// Key is the stable identifier stored in profiles.
	Key string
	// Label is the display name shown in the profile builder.
	Label string
	// Whether is what the topic asks, as it reads after the word "whether".
	Whether string
	// Names lists the DoesTheDogDie topic names that map to this key. A yes on
	// any of them flags the key.
	Names []string
}

// Category groups related topics under a heading in the profile builder.
type Category struct {
	// Name is the heading shown above the category's topics.
	Name string
	// Topics lists the vetoes in the category in display order.
	Topics []Topic
}

// Catalog is the curated set of hard vetoes, grouped by category. It is a broad
// but deliberate subset of the DoesTheDogDie taxonomy: concrete content triggers a
// family might avoid, not production notes, politics, or spoiler flags. Every name
// in Names was taken from live API responses on 2026-07-13.
var Catalog = []Category{
	{Name: "Animals", Topics: []Topic{
		{Key: "animal-death", Label: "An animal dies", Whether: "an animal dies", Names: []string{"an animal dies", "there's a dead animal"}},
		{Key: "dog-death", Label: "A dog dies", Whether: "a dog dies", Names: []string{"a dog dies"}},
		{Key: "cat-death", Label: "A cat dies", Whether: "a cat dies", Names: []string{"a cat dies"}},
		{Key: "horse-death", Label: "A horse dies", Whether: "a horse dies", Names: []string{"a horse dies"}},
		{Key: "pet-death", Label: "A pet dies", Whether: "a pet dies", Names: []string{"a pet dies"}},
		{Key: "animal-abuse", Label: "Animals are abused", Whether: "animals are abused", Names: []string{"animals are abused", "there's dog fighting"}},
	}},
	{Name: "Death & loss", Topics: []Topic{
		{Key: "parent-death", Label: "A parent dies", Whether: "a parent dies", Names: []string{"a parent dies"}},
		{Key: "child-death", Label: "A child dies", Whether: "a child dies", Names: []string{"a kid dies", "a baby is stillborn"}},
		{Key: "family-death", Label: "A family member dies", Whether: "a family member dies", Names: []string{"a family member dies"}},
		{Key: "major-death", Label: "A major character dies", Whether: "a major character dies", Names: []string{"a major character dies"}},
		{Key: "toy-destroyed", Label: "A cherished toy is destroyed", Whether: "a cherished toy is destroyed", Names: []string{"A child's dear toy is destroyed"}},
		{Key: "sad-ending", Label: "The ending is sad", Whether: "the ending is sad", Names: []string{"the ending is sad"}},
	}},
	{Name: "Scary & supernatural", Topics: []Topic{
		{Key: "jump-scares", Label: "Jump scares", Whether: "there are jump scares", Names: []string{"there are jump scares"}},
		{Key: "ghosts", Label: "Ghosts", Whether: "there are ghosts", Names: []string{"there's ghosts"}},
		{Key: "possession", Label: "Possession", Whether: "someone is possessed", Names: []string{"someone is possessed"}},
		{Key: "demons", Label: "Demons or Hell", Whether: "there are demons or Hell", Names: []string{"there's demons or Hell"}},
		{Key: "clowns", Label: "Clowns", Whether: "there are clowns", Names: []string{"there are clowns"}},
		{Key: "body-horror", Label: "Body horror", Whether: "there is body horror", Names: []string{"there's body horror"}},
		{Key: "claustrophobia", Label: "Claustrophobic scenes", Whether: "there are claustrophobic scenes", Names: []string{"there's a claustrophobic scene"}},
	}},
	{Name: "Phobias", Topics: []Topic{
		{Key: "spiders", Label: "Spiders", Whether: "there are spiders", Names: []string{"there are spiders"}},
		{Key: "snakes", Label: "Snakes", Whether: "there are snakes", Names: []string{"there are snakes"}},
		{Key: "bugs", Label: "Bugs", Whether: "there are bugs", Names: []string{"there are bugs"}},
		{Key: "sharks", Label: "Sharks", Whether: "there are sharks", Names: []string{"there are sharks"}},
		{Key: "gators", Label: "Alligators or crocodiles", Whether: "there are alligators or crocodiles", Names: []string{"there's an alligator or crocodile"}},
		{Key: "deep-water", Label: "Open water", Whether: "there is open water", Names: []string{"there's natural bodies of water"}},
		{Key: "trypophobia", Label: "Trypophobic content", Whether: "there is trypophobic content", Names: []string{"trypophobic content is shown"}},
	}},
	{Name: "Violence & gore", Topics: []Topic{
		{Key: "blood-gore", Label: "Blood or gore", Whether: "there is blood or gore", Names: []string{"there's blood/gore", "there's excessive gore"}},
		{Key: "gun-violence", Label: "Gun violence", Whether: "there is gun violence", Names: []string{"there's gun violence"}},
		{Key: "torture", Label: "Torture", Whether: "there is torture", Names: []string{"there's torture"}},
		{Key: "stabbing", Label: "Someone is stabbed", Whether: "someone is stabbed", Names: []string{"someone is stabbed"}},
		{Key: "decapitation", Label: "Decapitation", Whether: "someone is decapitated", Names: []string{"there's decapitation"}},
		{Key: "burned-alive", Label: "Someone is burned alive", Whether: "someone is burned alive", Names: []string{"someone is burned alive"}},
		{Key: "buried-alive", Label: "Someone is buried alive", Whether: "someone is buried alive", Names: []string{"someone is buried alive"}},
	}},
	{Name: "Heavy themes", Topics: []Topic{
		{Key: "domestic-violence", Label: "Domestic violence", Whether: "there is domestic violence", Names: []string{"there's domestic violence"}},
		{Key: "child-abuse", Label: "Child abuse", Whether: "there is child abuse", Names: []string{"there's child abuse"}},
		{Key: "kidnapping", Label: "Kidnapping", Whether: "someone is kidnapped", Names: []string{"someone is kidnapped", "an infant is abducted"}},
		{Key: "self-harm", Label: "Self harm", Whether: "someone harms themselves", Names: []string{"someone self harms"}},
		{Key: "suicide", Label: "Suicide", Whether: "there is a suicide", Names: []string{"someone dies by suicide", "Someone attempts suicide"}},
		{Key: "sexual-assault", Label: "Sexual assault", Whether: "there is sexual assault", Names: []string{"someone is sexually assaulted", "sexual assault is mentioned"}},
	}},
	{Name: "Medical", Topics: []Topic{
		{Key: "needles", Label: "Needles", Whether: "needles are used", Names: []string{"needles/syringes are used"}},
		{Key: "hospital", Label: "Hospital scenes", Whether: "there are hospital scenes", Names: []string{"there's a hospital scene"}},
		{Key: "cancer", Label: "Cancer", Whether: "someone has cancer", Names: []string{"someone has cancer"}},
		{Key: "seizure", Label: "Seizures", Whether: "someone has a seizure", Names: []string{"someone has a seizure"}},
		{Key: "heart-attack", Label: "Heart attack", Whether: "someone has a heart attack", Names: []string{"someone has a heart attack"}},
	}},
	{Name: "Gross-out", Topics: []Topic{
		{Key: "vomit", Label: "Vomiting", Whether: "someone vomits", Names: []string{"someone vomits"}},
		{Key: "defecation", Label: "Defecation", Whether: "someone defecates", Names: []string{"someone defecates"}},
		{Key: "spitting", Label: "Spitting", Whether: "someone spits", Names: []string{"there's spitting"}},
	}},
	{Name: "Vehicles", Topics: []Topic{
		{Key: "car-crash", Label: "Car crash", Whether: "there is a car crash", Names: []string{"a car crashes", "a person is hit by a car"}},
		{Key: "plane-crash", Label: "Plane crash", Whether: "there is a plane crash", Names: []string{"a plane crashes"}},
	}},
	{Name: "Mature content", Topics: []Topic{
		{Key: "sexual-content", Label: "Sexual content", Whether: "there is sexual content", Names: []string{"there is sexual content"}},
		{Key: "nudity", Label: "Nudity", Whether: "there is nudity", Names: []string{"there are nude scenes"}},
		{Key: "drug-use", Label: "Drug use", Whether: "someone uses drugs", Names: []string{"someone uses drugs", "someone overdoses"}},
		{Key: "alcohol-abuse", Label: "Alcohol abuse", Whether: "someone abuses alcohol", Names: []string{"alcohol abuse"}},
	}},
}

// topicKeys maps lowercased DoesTheDogDie topic names to curated keys. Built once
// from Catalog so the grouped list stays the single source of truth.
var topicKeys = buildTopicKeys()

// buildTopicKeys inverts Catalog into the name-to-key lookup used at match time.
func buildTopicKeys() map[string]string {
	keys := make(map[string]string)
	for _, cat := range Catalog {
		for _, topic := range cat.Topics {
			for _, name := range topic.Names {
				keys[strings.ToLower(name)] = topic.Key
			}
		}
	}
	return keys
}

// Whether returns what a topic key asks, as it reads after the word "whether",
// or the key itself when the catalog lacks it.
func Whether(key string) string {
	for _, c := range Catalog {
		for _, t := range c.Topics {
			if t.Key == key {
				return t.Whether
			}
		}
	}
	return key
}
