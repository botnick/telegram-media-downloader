package sight

// A picture and a sentence each go through a transformer that ends in one
// vector; the vectors are close when the sentence says what the picture shows.

const (
	width = 768 // of every row inside both networks
	heads = 12
	least = 1e-5
	Size  = 512 // of the vectors that come out
)
