package executor

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // Register JPEG headers for image.DecodeConfig.
	_ "image/png"  // Register PNG headers for image.DecodeConfig.
)

var ErrChatImages = errors.New("use up to four PNG or JPEG images, 6 MiB total, 16 megapixels each")

func ValidateChatImages(images []ChatImage) error {
	if len(images) > 4 {
		return ErrChatImages
	}
	remaining := 6 << 20
	for _, pic := range images {
		remaining -= len(pic.Data)
		if remaining < 0 {
			return ErrChatImages
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(pic.Data))
		if err != nil || (format != "png" && format != "jpeg") || "image/"+format != pic.MIME || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > 16_000_000/cfg.Height {
			return ErrChatImages
		}
	}
	return nil
}
