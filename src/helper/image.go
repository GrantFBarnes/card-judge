package helper

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime/multipart"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const MaxByteSizeUpload = 32_000_000 // 32 MB
const maxByteSizeDB = 65_000         // 65 KB
const maxPixels = 12_500_000

func GetImageFileBytes(file multipart.File) ([]byte, error) {
	imageBytes, err := io.ReadAll(file)
	if err != nil {
		return nil, errors.New("Failed to read image bytes.")
	}

	if len(imageBytes) > maxByteSizeDB {
		config, format, err := image.DecodeConfig(bytes.NewReader(imageBytes))
		if err != nil {
			return nil, errors.New("Failed to decode image config.")
		}

		if format == "gif" {
			return nil, fmt.Errorf("GIF cannot be larger than %.2f KB.", maxByteSizeDB/1000.0)
		}

		if config.Width <= 0 || config.Height <= 0 || config.Width*config.Height > maxPixels {
			return nil, fmt.Errorf("Image cannot be larger than %.2f megapixels.", maxPixels/1_000_000.0)
		}

		img, _, err := image.Decode(bytes.NewReader(imageBytes))
		if err != nil {
			return nil, errors.New("Failed to decode image.")
		}
		return getReducedFileBytesImage(img, format, len(imageBytes))
	}

	return imageBytes, nil
}

func getReducedFileBytesImage(origImg image.Image, format string, origByteSize int) ([]byte, error) {
	bounds := origImg.Bounds()
	origW := bounds.Dx()
	origH := bounds.Dy()
	var buf bytes.Buffer

	scaleFactor := 0.9
	scale := min(scaleFactor, math.Sqrt(4*float64(maxByteSizeDB)/float64(origByteSize)))
	minDimension := 10
	for ; ; scale *= scaleFactor {
		width := int(float64(origW) * scale)
		height := int(float64(origH) * scale)
		if width <= minDimension || height <= minDimension {
			break
		}

		newImg := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.BiLinear.Scale(newImg, newImg.Bounds(), origImg, bounds, draw.Src, nil)

		buf.Reset()
		if err := encodeByFormat(&buf, newImg, format); err != nil {
			return nil, errors.New("Failed to encode reduced image.")
		}
		if buf.Len() <= maxByteSizeDB {
			return buf.Bytes(), nil
		}
	}

	return nil, errors.New("Failed to reduce image.")
}

func encodeByFormat(w io.Writer, img image.Image, format string) error {
	switch format {
	case "jpeg":
		return jpeg.Encode(w, img, nil)
	case "png":
		encoder := png.Encoder{CompressionLevel: png.BestCompression}
		return encoder.Encode(w, img)
	case "webp":
		// Go's x/image/webp only supports decoding, not encoding; fallback to PNG
		encoder := png.Encoder{CompressionLevel: png.BestCompression}
		return encoder.Encode(w, img)
	case "gif":
		return gif.Encode(w, img, nil)
	default:
		return errors.New("Unsupported image format.")
	}
}
