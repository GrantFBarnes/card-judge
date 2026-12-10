package helper

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxByteSize = 65000

func GetImageFileBytes(file multipart.File) ([]byte, error) {
	imageBytes, err := io.ReadAll(file)
	if err != nil {
		return nil, errors.New("Failed to read image bytes.")
	}

	if len(imageBytes) > maxByteSize {
		_, format, err := image.DecodeConfig(bytes.NewReader(imageBytes))
		if err != nil {
			return nil, errors.New("Failed to decode image config.")
		}

		if format == "gif" {
			gif, err := gif.DecodeAll(bytes.NewReader(imageBytes))
			if err != nil {
				return nil, errors.New("Failed to decode GIF.")
			}
			return getReducedFileBytesGIF(gif)
		}

		img, _, err := image.Decode(bytes.NewReader(imageBytes))
		if err != nil {
			return nil, errors.New("Failed to decode image.")
		}
		return getReducedFileBytesImage(img, format)
	}

	return imageBytes, nil
}

func getReducedFileBytesImage(origImg image.Image, format string) ([]byte, error) {
	bounds := origImg.Bounds()
	origW := bounds.Dx()
	origH := bounds.Dy()
	var buf bytes.Buffer

	scaleFactor := 0.8
	minDimension := 10
	for scale := scaleFactor; ; scale *= scaleFactor {
		width := int(float64(origW) * scale)
		height := int(float64(origH) * scale)
		if width <= minDimension || height <= minDimension {
			break
		}

		newImg := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.BiLinear.Scale(newImg, newImg.Bounds(), origImg, bounds, draw.Src, nil)

		buf.Reset()
		if err := encodeByFormat(&buf, newImg, format); err != nil {
			return nil, errors.New("Failed to encode image.")
		}
		if buf.Len() <= maxByteSize {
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

func getReducedFileBytesGIF(origGIF *gif.GIF) ([]byte, error) {
	if len(origGIF.Image) == 0 {
		return nil, errors.New("GIF has no frames.")
	}

	baseGIF := getReducedSizeGIF(origGIF)

	// Check if resizing alone already brought the GIF under maxByteSize
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, baseGIF); err == nil && buf.Len() <= maxByteSize {
		return buf.Bytes(), nil
	}

	// skip frames to reduce size
	numFrames := len(baseGIF.Image)
	for frameSkipCount := 2; frameSkipCount < numFrames; frameSkipCount++ {
		newGIF := getReducedFramesGIF(baseGIF, frameSkipCount)

		buf.Reset()
		if err := gif.EncodeAll(&buf, newGIF); err != nil {
			return nil, errors.New("Failed to encode GIF.")
		}
		if buf.Len() <= maxByteSize {
			return buf.Bytes(), nil
		}
	}

	return nil, errors.New("Failed to reduce GIF.")
}

func getReducedSizeGIF(origGIF *gif.GIF) *gif.GIF {
	origW := origGIF.Config.Width
	origH := origGIF.Config.Height
	if origW == 0 || origH == 0 {
		origW = origGIF.Image[0].Bounds().Dx()
		origH = origGIF.Image[0].Bounds().Dy()
	}

	scale := 1.0
	maxDimensionGIF := 100
	if origW > maxDimensionGIF || origH > maxDimensionGIF {
		scale = float64(maxDimensionGIF) / float64(max(origW, origH))
	}
	newW := max(1, int(float64(origW)*scale))
	newH := max(1, int(float64(origH)*scale))

	origCanvas := image.NewRGBA(image.Rect(0, 0, origW, origH))
	dstRect := image.Rect(0, 0, newW, newH)

	disposals := make([]byte, len(origGIF.Image))
	for i := range disposals {
		disposals[i] = gif.DisposalNone
	}

	resized := &gif.GIF{
		Image:     make([]*image.Paletted, len(origGIF.Image)),
		Delay:     origGIF.Delay,
		LoopCount: origGIF.LoopCount,
		Disposal:  disposals,
		Config: image.Config{
			ColorModel: origGIF.Config.ColorModel,
			Width:      newW,
			Height:     newH,
		},
	}

	for i, frame := range origGIF.Image {
		var prevCanvas *image.RGBA
		if i < len(origGIF.Disposal) && origGIF.Disposal[i] == gif.DisposalPrevious {
			prevCanvas = image.NewRGBA(origCanvas.Bounds())
			copy(prevCanvas.Pix, origCanvas.Pix)
		}

		// Composite delta frame onto the persistent full-sized canvas
		frameBounds := frame.Bounds()
		draw.Draw(origCanvas, frameBounds, frame, frameBounds.Min, draw.Over)

		// Scale the complete composited canvas
		scaledRGBA := image.NewRGBA(dstRect)
		draw.ApproxBiLinear.Scale(scaledRGBA, dstRect, origCanvas, origCanvas.Bounds(), draw.Src, nil)

		paletted := image.NewPaletted(dstRect, frame.Palette)
		draw.Draw(paletted, dstRect, scaledRGBA, image.Point{}, draw.Src)
		resized.Image[i] = paletted

		// Handle frame disposal for the next frame
		if i < len(origGIF.Disposal) {
			switch origGIF.Disposal[i] {
			case gif.DisposalBackground:
				draw.Draw(origCanvas, frameBounds, image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				if prevCanvas != nil {
					origCanvas = prevCanvas
				}
			}
		}
	}

	return resized
}

func getReducedFramesGIF(origGIF *gif.GIF, frameSkipCount int) *gif.GIF {
	newGIF := &gif.GIF{
		LoopCount:       origGIF.LoopCount,
		BackgroundIndex: origGIF.BackgroundIndex,
		Config:          origGIF.Config,
	}

	for i, img := range origGIF.Image {
		delay := 0
		if i < len(origGIF.Delay) {
			delay = origGIF.Delay[i]
		}

		if i%frameSkipCount == 0 {
			newGIF.Image = append(newGIF.Image, img)
			newGIF.Delay = append(newGIF.Delay, delay)
			if i < len(origGIF.Disposal) {
				newGIF.Disposal = append(newGIF.Disposal, origGIF.Disposal[i])
			}
		} else {
			// Add skipped frame's delay to the previous kept frame to preserve playback speed
			newGIF.Delay[len(newGIF.Delay)-1] += delay
		}
	}

	return newGIF
}
