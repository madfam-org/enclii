import { AsciiArt } from '@/components/ascii-art/ascii-art'
import { AsciiTrack } from '@/components/ascii-art/ascii-track'
import { day, headlight, night, signalGreen, train } from '@/lib/ascii-art/art.generated'

// Where things stand on the scene's grid, in character cells: the same places
// as on the page that ends `enclii login`.
const SIGNAL_COLUMN = 41
const SCENE_ROWS = 10

const cell = (column: number, row: number) => ({ left: `${column}ch`, top: `${row * 1.2}em` })

/**
 * A train with a clear signal, by day or by night. It is decoration, hidden
 * from screen readers; the headline says what the page is about.
 */
export function HeroScene() {
  return (
    <div className="scene" aria-hidden="true">
      <div className="px-5 sm:px-6 lg:px-8">
        <div className="scene-stage ascii-art mx-auto max-w-6xl">
          <div className="scene-night" style={cell(0, 0)}>
            <AsciiArt sprite={night} />
          </div>
          <div className="scene-day" style={cell(0, 0)}>
            <AsciiArt sprite={day} />
          </div>
          <div style={cell(SIGNAL_COLUMN, SCENE_ROWS - signalGreen.rows.length)}>
            <AsciiArt sprite={signalGreen} />
          </div>
          <div className="ascii-roll">
            <div className="absolute" style={cell(0, SCENE_ROWS - train.rows.length)}>
              <AsciiArt sprite={train} />
            </div>
            <div className="absolute" style={cell(train.width + 1, SCENE_ROWS - 3)}>
              <AsciiArt sprite={headlight} />
            </div>
          </div>
        </div>
      </div>
      <AsciiTrack />
    </div>
  )
}
