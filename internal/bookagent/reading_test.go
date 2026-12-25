package bookagent

import "testing"

func TestReadingFormats(t *testing.T) {
	var r Records
	for kind, data := range map[string]string{
		"history":   "\ufefftitle,author,publication_year,isbn,date_read,,\nNorth,A,,,01/02/2020,,\nNorth,A,,,,,\n",
		"shortlist": "filename,note\n",
		"set-aside": "title,author,isbn,date_stopped,reason\nSouth,B,,2/3/2024,private\n",
		"ratings":   "title,author,rating,rated_on\nWest,C,4,12/31/2023\n",
	} {
		if err := r.Parse(kind, []byte(data)); err != nil {
			t.Fatal(kind, err)
		}
	}
	if len(r.History) != 2 || r.History[0].Date != "2020-01-02" || r.History[1].Date != "" || r.Stopped[0].Date != "2024-02-03" || r.Ratings[0].Rating != 4 || len(r.Shortlist) != 0 {
		t.Fatal("wrong records")
	}
	for kind, data := range map[string][]string{
		"history":   {"title,author,publication_year,isbn,date_read\nT,A,,,02/30/2023", "title,author,publication_year,isbn,date_read\nT,A,,", "title,author,publication_year,isbn,date_read,title"},
		"shortlist": {"filename,note\n../a.epub,x", "filename,note\na.epub,x\na.epub,y", "filename,note\nx.epub,\"partial"},
		"ratings":   {"title,author,rating,rated_on\nA,B,6,", "title,author,rating,rated_on\nA,B,4,\nA,B,1,"},
		"set-aside": {"title,reason\nA,x"},
	} {
		for _, bad := range data {
			if r.Parse(kind, []byte(bad)) == nil {
				t.Fatal(kind, bad)
			}
		}
	}
}
