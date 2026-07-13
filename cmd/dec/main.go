package main
import ("fmt";"github.com/nbd-wtf/go-nostr/nip19")
func main(){ _,v,_:=nip19.Decode("npub1m2jphmdkskgnvwl5gplksl9e0zwv2sldqf9mwlpz6tyymz84g9fsqr3wgu"); fmt.Print(v.(string)) }
