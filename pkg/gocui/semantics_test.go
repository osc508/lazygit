package gocui

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTextAreaCursorIndex(t *testing.T) {
	textArea := &TextArea{}
	textArea.TypeString("héj\nyou")
	assert.Equal(t, 7, textArea.GetCursorIndex())

	for index, expected := range map[int]string{0: "Xhéj\nyou", 2: "héXj\nyou", 4: "héj\nXyou", 7: "héj\nyouX", 99: "héj\nyouX"} {
		textArea.Clear()
		textArea.TypeString("héj\nyou")
		textArea.SetCursorIndex(index)
		assert.Equal(t, min(index, 7), textArea.GetCursorIndex())
		textArea.TypeString("X")
		assert.Equal(t, expected, textArea.GetUnwrappedContent())
	}
}

func TestViewVisibleLines(t *testing.T) {
	view := NewView("name", 0, 0, 10, 4, OutputNormal)
	view.SetContent("one\ntwo\nthree\nfour\nfive")

	assert.Equal(t, 3, view.InnerHeight())
	assert.Equal(t, []string{"one", "two", "three"}, view.VisibleLines())
	view.SetOrigin(0, 3)
	assert.Equal(t, []string{"four", "five"}, view.VisibleLines())

	view.SetContent("")
	view.SetOrigin(0, 0)
	assert.LessOrEqual(t, len(view.VisibleLines()), 1)
}
