package keyboard

// layout tells which key of the US layout types a character.
type layout struct {
	lang                 string
	plain, plainKeys     string
	shifted, shiftedKeys string
}

// layouts are the standard layouts of xkeyboard-config, without the characters that are
// ASCII anyway. If several have a character, the first one counts, unless the user has
// one of the others.
//
//nolint:gosmopolitan // that is what they are about
var layouts = []layout{
	{
		"ru", // Russian
		"ёйцукенгшщзхъфывапролджэячсмитьбю", "`qwertyuiop[]asdfghjkl;'zxcvbnm,.",
		"ЁЙЦУКЕНГШЩЗХЪФЫВАПРОЛДЖЭЯЧСМИТЬБЮ", "~QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>",
	},
	{
		"uk", // Ukrainian
		"йцукенгшщзхїґфівапролджєячсмитьбю", "qwertyuiop[]\\asdfghjkl;'zxcvbnm,.",
		"\u02bcЙЦУКЕНГШЩЗХЇҐФІВАПРОЛДЖЄЯЧСМИТЬБЮ", "~QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM<>",
	},
	{
		"be", // Belarusian
		"ёйцукенгшўзхфывапролджэячсмітьбю", "`qwertyuiop[asdfghjkl;'zxcvbnm,.",
		"ЁЙЦУКЕНГШЎЗХФЫВАПРОЛДЖЭЯЧСМІТЬБЮ", "~QWERTYUIOP{ASDFGHJKL:\"ZXCVBNM<>",
	},
	{
		"kk", // Kazakh
		"әіңғүұқөһйцукенгшщзхъфывапролджэячсмитьбю", "2345890-=qwertyuiop[]asdfghjkl;'zxcvbnm,.",
		"ӘІҢҒҮҰҚӨҺЙЦУКЕНГШЩЗХЪФЫВАПРОЛДЖЭЯЧСМИТЬБЮ", "@#$%*()_+QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>",
	},
	{
		"bg", // Bulgarian (BDS)
		"уеишщксдзцьяаожгтнвмчюйъэфхпрлб", "wertyuiop[asdfghjkl;'zxcvbnm,./",
		"ыУЕИШЩКСДЗЦѝЯАОЖГТНВМЧЮЙЪЭФХПРЛБ", "QWERTYUIOP{ASDFGHJKL:\"ZXCVBNM<>?",
	},
	{
		"mk", // Macedonian
		"љњертѕуиопшѓжасдфгхјклчќзџцвбнм", "qwertyuiop[]\\asdfghjkl;'zxcvbnm",
		"ЉЊЕРТЅУИОПШЃЖАСДФГХЈКЛЧЌЗЏЦВБНМ", "QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM",
	},
	{
		"sr", // Serbian
		"љњертзуиопшђжасдфгхјклчћжџцвбнм", "qwertyuiop[]\\asdfghjkl;'zxcvbnm",
		"ЉЊЕРТЗУИОПШЂЖАСДФГХЈКЛЧЋЖЏЦВБНМ", "QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM",
	},
	{
		"el", // Greek. Shift with w and with s both type Σ, it counts as S
		"ςερτυθιοπασδφγηξκλζχψωβνμ", "wertyuiopasdfghjklzxcvbnm",
		"ΕΡΤΥΘΙΟΠΑΣΔΦΓΗΞΚΛΖΧΨΩΒΝΜ", "ERTYUIOPASDFGHJKLZXCVBNM",
	},
	{"he", // Hebrew
		"קראטוןםפשדגכעיחלךףזסבהנמצתץ", "ertyuiopasdfghjkl;zxcvbnm,.", "", ""},
	{
		"ar", // Arabic
		"ذضصثقفغعهخحجدشسيبلاتنمكطئءؤرﻻىةوزظ", "`qwertyuiop[]asdfghjkl;'zxcvbnm,./",
		"\u0651\u064e\u064b\u064f\u064cﻹإ\u0650\u064dﻷأ\u0640\u0652ﻵآ", "~QWERTYASGHJXBN",
	},
	{
		"fa", // Persian
		"ضصثقفغعهخحجچشسیبلاتنمکگظطزرذدپو", "qwertyuiop[]asdfghjkl;'zxcvbnm,",
		"\u0640\u0652\u064c\u064d\u064b\u064f\u0650\u064e\u0651ؤئيإأآةك\u0653ژ\u0670\u0654ء", "_QWERTYUIASDFGHJZXCVNM",
	},
	{
		"th", // Thai (Kedmanee)
		"ๅภถ\u0e38\u0e36คตจขช\u0e46ไำพะ\u0e31\u0e35รนยบลฃฟหกดเ\u0e49\u0e48าสวงผปแอ\u0e34\u0e37ทมใฝ", "14567890-=qwertyuiop[]\\asdfghjkl;'zxcvbnm,./",
		"\u0e39ฎฑธ\u0e4d\u0e4aณฯญฐฅฤฆฏโฌ\u0e47\u0e4bษศซฉฮ\u0e3a\u0e4cฒฬฦ", "^ERTYUIOP{|ASDFGHJKL:CVBN<>?",
	},
	{
		"ka", // Georgian
		"ქწერტყუიოპასდფგჰჯკლზხცვბნმ", "qwertyuiopasdfghjklzxcvbnm",
		"ჭღთშჟძჩ", "WRTSJZC",
	},
	{
		"hy", // Armenian (Eastern)
		"ֆձօէղճփբսմուկըթծցջվգեանիտհպրժդչյզլքխշռ", "120-=qwertyuiop[]asdfghjkl;'zxcvbnm,./",
		"ՖՁևՕԷՂՃՓԲՍՄՈՒԿԸԹԾՑՋՎԳԵԱՆԻՏՀՊՐԺԴՉՅԶԼՔԽՇՌ", "!@&)_+QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>?",
	},
	{
		"hi", // Devanagari (InScript)
		"\u094a\u0943\u094c\u0948\u093e\u0940\u0942बहगदजड\u093c\u0949\u094b\u0947\u094d\u093f\u0941परकतचट\u0946\u0902मनवलसय", "`=qwertyuiop[]\\asdfghjkl;'zxcvbnm/",
		"ऒऍ\u0945\u0903ऋऔऐआईऊभङघधझढञऑओएअइउफऱखथछठऎ\u0901णऩऴळशषय़", "~!@_+QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM<?",
	},
	{
		"ko", // Korean (Dubeolsik), a letter alone
		"ㅂㅈㄷㄱㅅㅛㅕㅑㅐㅔㅁㄴㅇㄹㅎㅗㅓㅏㅣㅋㅌㅊㅍㅠㅜㅡ", "qwertyuiopasdfghjklzxcvbnm",
		"ㅃㅉㄸㄲㅆㅒㅖ", "QWERTOP",
	},
}
