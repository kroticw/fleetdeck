// The value types of cmd/fleetdeck-window/capsules_darwin.h, declared again for
// the Swift layer with the same layout: the window passes fd_bar by pointer and
// receives fd_capsule_frame by value.
#ifndef FLEETDECK_CAPSULE_TYPES_H
#define FLEETDECK_CAPSULE_TYPES_H

typedef struct {
  const char *mode;
  const char *brandName, *brandVersion;
  const char *fleetName, *fleetLabel, *fleetAll, *fleetAdd;
  const char **fleetNames;
  const int *fleetWaiting, *fleetCurrent;
  int fleetCount;
  const char *limitsLabel, *busyName, *busyText, *limitsTooltip;
  const double *busyRGB, *limitRGB;
  int limitCount;
  const char *menuTitle, *menuNote, *menuUpdated, *menuSources;
  const char **menuModelNames, **menuModelKinds;
  const double *menuModelRGB;
  int menuModelCount;
  const char **menuRowTitles, **menuRowTexts, **menuRowNotes;
  const double *menuRowPct, *menuRowRGB;
  const int *menuRowModel;
  int menuRowCount;
  const char *updateText, *updateAction;
  const char **counterTexts;
  const double *counterRGB;
  const int *counterHollow;
  int counterCount;
  const char *themeLabel;
  const char *themeLabels[3];
  int themeSegment;
  const char *settingsLabel;
  const double *accentRGB;
  double frameMinWidth;
} fd_bar;

typedef struct {
  double x, w;
  int visible;
} fd_capsule_frame;

#endif
